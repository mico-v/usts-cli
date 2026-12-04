package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

func localTransport(t *testing.T, server *httptest.Server, options TransportOptions) *Transport {
	t.Helper()
	options.Launch = map[string]string{"USTS_ALLOW_CUSTOM_HOST": "1", "USTS_ALLOW_INSECURE_HTTP": "1"}
	transport, err := NewTransport(server.URL+"/jwglxt", options)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(server.URL, "https:") {
		// Trust only this test server; production TLS verification is unchanged.
		network := transport.httpClient.Transport.(*http.Transport)
		network.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	}
	t.Cleanup(transport.CloseIdleConnections)
	return transport
}

func TestNetworkDefaultsAndValidation(t *testing.T) {
	for _, limit := range []int{0, 1, 8, MaxConcurrentRequestsLimit} {
		network, actual, err := newHTTPTransport(NetworkOptions{MaxConcurrentRequests: limit})
		if err != nil {
			t.Fatal(err)
		}
		if limit == 0 {
			limit = DefaultMaxConcurrentRequests
		}
		if actual != limit || network.MaxConnsPerHost != limit || network.MaxIdleConnsPerHost != limit ||
			!network.ForceAttemptHTTP2 || network.DialContext == nil || network.Proxy == nil ||
			network.TLSHandshakeTimeout <= 0 || network.ResponseHeaderTimeout < DownloadRequestTimeout {
			t.Fatalf("incomplete network defaults: %+v", network)
		}
		network.CloseIdleConnections()
	}
	for _, limit := range []int{-1, MaxConcurrentRequestsLimit + 1} {
		_, err := NewTransport("https://jwgl.usts.edu.cn/jwglxt", TransportOptions{
			Network: NetworkOptions{MaxConcurrentRequests: limit},
		})
		if !domain.IsCode(err, domain.CodeConfiguration) {
			t.Fatalf("limit %d: error = %v", limit, err)
		}
	}
}

func TestConnectionReuseAndCloseIdleConnections(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()
	transport := localTransport(t, server, TransportOptions{})
	var reused []bool
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = append(reused, info.Reused) },
	})
	for i := 0; i < 3; i++ {
		if _, err := transport.Get(ctx, "/test", EffectRead); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			transport.CloseIdleConnections()
		}
	}
	if len(reused) != 3 || reused[0] || !reused[1] || reused[2] {
		t.Fatalf("reuse = %v, want [false true false]", reused)
	}
}

func TestConcurrencyBoundAndQueuedCancellation(t *testing.T) {
	for _, useHTTP2 := range []bool{false, true} {
		name := "HTTP1"
		if useHTTP2 {
			name = "HTTP2"
		}
		t.Run(name, func(t *testing.T) {
			const limit = 4
			started := make(chan int, limit+1)
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			var calls atomic.Int32
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				started <- r.ProtoMajor
				select {
				case <-release:
					_, _ = io.WriteString(w, "ok")
				case <-r.Context().Done():
				}
			}))
			server.EnableHTTP2 = useHTTP2
			if useHTTP2 {
				server.StartTLS()
			} else {
				server.Start()
			}
			defer server.Close()
			defer unblock()
			transport := localTransport(t, server, TransportOptions{})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			results := make(chan error, limit)
			for i := 0; i < limit; i++ {
				go func() {
					_, err := transport.Get(ctx, "/test", EffectRead)
					results <- err
				}()
			}
			for i := 0; i < limit; i++ {
				select {
				case proto := <-started:
					if useHTTP2 && proto != 2 {
						t.Fatalf("protocol = HTTP/%d, want HTTP/2", proto)
					}
				case <-ctx.Done():
					t.Fatal("requests did not run concurrently")
				}
			}
			// All slots are occupied. This request must time out in the queue,
			// without reaching the server or leaving a leaked semaphore token.
			_, err := transport.Do(ctx, Request{
				Target: "/queued", Effect: EffectRead, TotalTimeout: 40 * time.Millisecond,
			})
			if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != limit {
				t.Fatalf("queued request: err=%v, calls=%d", err, calls.Load())
			}
			unblock()
			for i := 0; i < limit; i++ {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := transport.Get(ctx, "/after", EffectRead); err != nil {
				t.Fatalf("request after queue cancellation: %v", err)
			}
		})
	}
}

func TestCanceledContextDoesNotSendOrRetry(t *testing.T) {
	var calls, notices, sleeps atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	transport := localTransport(t, server, TransportOptions{
		OnRetry: func(RetryNotice) { notices.Add(1) },
		Sleep:   func(context.Context, time.Duration) error { sleeps.Add(1); return nil },
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := transport.Get(ctx, "/test", EffectRead)
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 || notices.Load() != 0 || sleeps.Load() != 0 {
		t.Fatalf("err=%v calls=%d notices=%d sleeps=%d", err, calls.Load(), notices.Load(), sleeps.Load())
	}
	app, ok := domain.AsAppError(err)
	if !ok || app.Retryable {
		t.Fatalf("cancellation must not be retryable: %v", err)
	}
}

func TestTotalTimeoutBoundsBackoff(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer server.Close()
	backoff := make(chan struct{}, 1)
	transport := localTransport(t, server, TransportOptions{
		OnRetry: func(RetryNotice) { backoff <- struct{}{} },
		Random:  func() float64 { return 0 },
	})
	start := time.Now()
	_, err := transport.Do(context.Background(), Request{
		Target: "/test", Effect: EffectRead, TotalTimeout: 150 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
	select {
	case <-backoff:
	default:
		t.Fatal("did not exercise backoff")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("total timeout did not bound backoff: %v", elapsed)
	}
}

func TestRetryPolicyAndNoRetry(t *testing.T) {
	for _, tc := range []struct {
		effect   Effect
		noRetry  bool
		attempts int32
	}{
		{EffectRead, false, 3}, {EffectAuth, false, 3}, {EffectDownload, false, 2},
		{EffectMutation, false, 1}, {EffectDownloadMutation, false, 1},
		{"", false, 1}, {"unknown", false, 1}, {EffectRead, true, 1},
	} {
		t.Run(string(tc.effect)+"/"+map[bool]string{true: "no-retry", false: "default"}[tc.noRetry], func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
			}))
			defer server.Close()
			transport := localTransport(t, server, TransportOptions{
				Sleep: func(context.Context, time.Duration) error { return nil },
			})
			_, err := transport.Do(context.Background(), Request{
				Method: http.MethodPost, Target: "/test", Body: []byte("course=1"), Effect: tc.effect, NoRetry: tc.noRetry,
			})
			if err == nil || calls.Load() != tc.attempts {
				t.Fatalf("err=%v attempts=%d, want %d", err, calls.Load(), tc.attempts)
			}
			if tc.effect == EffectMutation || tc.effect == EffectDownloadMutation || tc.effect == "" || tc.effect == "unknown" {
				app, ok := domain.AsAppError(err)
				if !ok || app.Retryable {
					t.Fatalf("write error must not invite automatic retries: %v", err)
				}
			}
		})
	}
}

func TestMutationCannotBeTransparentlyReplayedOnReusedConnection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		body   []byte
	}{
		{"POST", http.MethodPost, []byte("course=1")},
		{"empty-POST", http.MethodPost, nil},
		{"unsafe-GET", http.MethodGet, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mutations atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/jwglxt/warm" {
					_, _ = io.WriteString(w, "warm")
					return
				}
				mutations.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close() // Submitted, but no response: outcome is unknown.
			}))
			defer server.Close()
			transport := localTransport(t, server, TransportOptions{})
			if _, err := transport.Get(context.Background(), "/warm", EffectRead); err != nil {
				t.Fatal(err)
			}
			var reused atomic.Bool
			ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) },
			})
			_, err := transport.Do(ctx, Request{
				Method: tc.method, Target: "/submit", Body: tc.body, Effect: EffectMutation,
				Header: http.Header{"Idempotency-Key": {"not-a-server-guarantee"}},
			})
			if err == nil || !reused.Load() || mutations.Load() != 1 {
				t.Fatalf("err=%v reused=%v mutations=%d", err, reused.Load(), mutations.Load())
			}
		})
	}
}

func TestHTTPStatusDoesNotTriggerTransportRetry(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		}))
		transport := localTransport(t, server, TransportOptions{})
		response, err := transport.PostForm(context.Background(), "/test", url.Values{}, "", EffectRead)
		server.Close()
		if err != nil || response == nil || response.StatusCode != status || calls.Load() != 1 {
			t.Fatalf("status=%d response=%v err=%v calls=%d", status, response, err, calls.Load())
		}
	}
}

func TestCookiesPersistAfterBodyReleasesConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "session=rotated; Path=/")
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()
	var idle atomic.Bool
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		PutIdleConn: func(err error) { idle.Store(err == nil) },
	})
	var persisted bool
	transport := localTransport(t, server, TransportOptions{
		OnCookiesChanged: func() {
			persisted = true
			if !idle.Load() {
				t.Error("persisted cookies before response body released connection")
			}
		},
	})
	if _, err := transport.Get(ctx, "/test", EffectRead); err != nil {
		t.Fatal(err)
	}
	if !persisted || transport.CookieHeader("/test") != "session=rotated" {
		t.Fatal("rotated cookies were not persisted")
	}
}

// Make sure transport cancellation also interrupts an in-flight body read, not
// only the dial/header phase. The server deliberately sends no terminating body.
func TestTotalTimeoutInterruptsBodyRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	transport := localTransport(t, server, TransportOptions{})
	_, err := transport.Do(context.Background(), Request{
		Target: "/test", Effect: EffectRead, TotalTimeout: 50 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestConcurrencySlotReleasedAfterBodyFailure(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", "100")
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()
	transport := localTransport(t, server, TransportOptions{Network: NetworkOptions{MaxConcurrentRequests: 1}})
	_, err := transport.Do(context.Background(), Request{Target: "/test", Effect: EffectRead, NoRetry: true})
	if err == nil {
		t.Fatal("expected incomplete body error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := transport.Get(ctx, "/test", EffectRead); err != nil {
		t.Fatalf("slot leaked after body failure: %v", err)
	}
}

// Verify dial failures still unwrap correctly for callers inspecting causes.
func TestTransportErrorPreservesCause(t *testing.T) {
	cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	err := effectTransportError(EffectMutation, "connection", cause.Error(), cause)
	if !errors.Is(err, cause) {
		t.Fatalf("lost cause: %v", err)
	}
}

func TestAttemptTimeoutRespectsEffect(t *testing.T) {
	for _, tc := range []struct {
		effect   Effect
		attempts int32
	}{
		{EffectRead, 3}, {EffectDownload, 2}, {EffectAuth, 1},
		{EffectMutation, 1}, {EffectDownloadMutation, 1},
	} {
		t.Run(string(tc.effect), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				<-r.Context().Done()
			}))
			defer server.Close()
			transport := localTransport(t, server, TransportOptions{
				Sleep: func(context.Context, time.Duration) error { return nil },
			})
			_, err := transport.Do(context.Background(), Request{
				Method: http.MethodPost, Target: "/test", Body: []byte("test=1"),
				Effect: tc.effect, Timeout: 40 * time.Millisecond,
			})
			if !domain.IsCode(err, domain.CodeRequestTimeout) || calls.Load() != tc.attempts {
				t.Fatalf("err=%v calls=%d, want %d", err, calls.Load(), tc.attempts)
			}
		})
	}
}

func TestBackoffDoesNotOccupyConcurrencySlot(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()
	sleeping := make(chan struct{})
	resume := make(chan struct{})
	transport := localTransport(t, server, TransportOptions{
		Network: NetworkOptions{MaxConcurrentRequests: 1},
		Sleep: func(ctx context.Context, _ time.Duration) error {
			close(sleeping)
			select {
			case <-resume:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := transport.Get(ctx, "/first", EffectRead)
		result <- err
	}()
	select {
	case <-sleeping:
	case <-ctx.Done():
		t.Fatal("request did not enter backoff")
	}
	otherCtx, otherCancel := context.WithTimeout(ctx, time.Second)
	defer otherCancel()
	if _, err := transport.Get(otherCtx, "/other", EffectRead); err != nil {
		t.Fatalf("sleeping retry occupied slot: %v", err)
	}
	close(resume)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestResponseBodyLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		length int64
		body   string
		code   domain.ErrorCode
		cause  error
	}{
		{"small-known", 2, "ok", "", nil},
		{"truncated-known", 3, "ok", "", io.ErrUnexpectedEOF},
		{"unknown", -1, "ok", "", nil},
		{"large-declared", maxResponseBytes + 1, "", domain.CodeProtocolChanged, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := readResponseBody(&http.Response{
				ContentLength: tc.length, Body: io.NopCloser(strings.NewReader(tc.body)),
			})
			if tc.code != "" {
				if !domain.IsCode(err, tc.code) {
					t.Fatalf("err=%v, want %s", err, tc.code)
				}
			} else if !errors.Is(err, tc.cause) || (err == nil && string(data) != tc.body) {
				t.Fatalf("body=%q err=%v", data, err)
			}
		})
	}
	// Unknown/chunked/gzip responses cannot bypass the same size cap.
	_, err := readResponseBody(&http.Response{
		ContentLength: -1, Body: io.NopCloser(io.LimitReader(repeatedByteReader{}, maxResponseBytes+1)),
	})
	if !domain.IsCode(err, domain.CodeProtocolChanged) {
		t.Fatalf("unbounded body: %v", err)
	}
}

type repeatedByteReader struct{}

func (repeatedByteReader) Read(data []byte) (int, error) {
	clear(data)
	return len(data), nil
}
