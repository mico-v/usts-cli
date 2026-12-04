package httpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Local latency is deliberately fixed: this measures the client's bounded
// concurrency, not throughput or safe request rates against the real server.
func BenchmarkTransport(b *testing.B) {
	payload := strings.Repeat("x", 1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Millisecond)
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	transport, err := NewTransport(server.URL+"/jwglxt", TransportOptions{
		Launch: map[string]string{"USTS_ALLOW_CUSTOM_HOST": "1", "USTS_ALLOW_INSECURE_HTTP": "1"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer transport.httpClient.CloseIdleConnections()

	b.Run("Sequential", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := transport.Get(context.Background(), "/test", EffectRead); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if _, err := transport.Get(context.Background(), "/test", EffectRead); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})
}
