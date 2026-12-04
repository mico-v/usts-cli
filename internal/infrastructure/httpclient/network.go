package httpclient

import (
	"io"
	"net"
	"net/http"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

const (
	DefaultMaxConcurrentRequests = 4
	MaxConcurrentRequestsLimit   = 32
)

// NetworkOptions bounds active requests, not just TCP connections: HTTP/2 can
// multiplex many streams over one connection. Zero selects the conservative
// default. Raising this limit is not a substitute for application rate limits.
type NetworkOptions struct {
	MaxConcurrentRequests int
	MinRequestInterval    time.Duration
}

func newHTTPTransport(options NetworkOptions) (*http.Transport, int, error) {
	if options.MinRequestInterval < 0 || options.MinRequestInterval > time.Minute {
		return nil, 0, domain.ConfigError("请求间隔必须在 0 到 60 秒之间")
	}
	limit := options.MaxConcurrentRequests
	if limit == 0 {
		limit = DefaultMaxConcurrentRequests
	}
	if limit < 1 || limit > MaxConcurrentRequestsLimit {
		return nil, 0, domain.ConfigError("网络并发数必须在 1 到 %d 之间", MaxConcurrentRequestsLimit)
	}
	// Clone the standard defaults rather than accidentally dropping proxy,
	// dialer, keep-alive or HTTP/2 settings in a handwritten Transport literal.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = limit
	transport.MaxIdleConnsPerHost = limit
	transport.MaxConnsPerHost = limit
	transport.IdleConnTimeout = 90 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	// PDF generation may take longer to produce headers than a normal query.
	// The per-attempt context still imposes the shorter normal query timeout.
	transport.ResponseHeaderTimeout = DownloadRequestTimeout
	transport.MaxResponseHeaderBytes = 1 << 20
	return transport, limit, nil
}

// CloseIdleConnections releases pooled connections without interrupting active
// requests. A Transport is shared across operations and closed by its owner.
func (t *Transport) CloseIdleConnections() {
	t.httpClient.CloseIdleConnections()
}

// net/http enforces Content-Length on its response body. For small, known-size
// responses allocate exactly once instead of growing io.ReadAll's buffer. Do
// not preallocate large untrusted lengths; unknown/gzip bodies remain bounded.
func readResponseBody(response *http.Response) ([]byte, error) {
	if response.ContentLength > maxResponseBytes {
		return nil, domain.NewError(domain.CodeProtocolChanged, "服务端响应超过 32 MiB 上限")
	}
	if response.ContentLength > 0 && response.ContentLength <= 64*1024 {
		data := make([]byte, int(response.ContentLength))
		_, err := io.ReadFull(response.Body, data)
		return data, err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, domain.NewError(domain.CodeProtocolChanged, "服务端响应超过 32 MiB 上限")
	}
	return data, nil
}
