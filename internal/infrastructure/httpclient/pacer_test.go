package httpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestPacerConcurrentStartsAndCancellation(t *testing.T) {
	p := newPacer(15 * time.Millisecond)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var starts []time.Time
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.wait(context.Background()); err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
		}()
	}
	wg.Wait()
	for i := 1; i < len(starts); i++ {
		if starts[i].Sub(starts[i-1]) < 10*time.Millisecond {
			t.Fatalf("starts not paced: %v", starts)
		}
	}
	p = newPacer(time.Second)
	if err := p.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := p.wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	// A canceled waiter must not advance the next start or reserve extra slots.
	if time.Until(p.next) > time.Second {
		t.Fatal("phantom reservation")
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if err := newPacer(0).wait(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestTransportPacesActualAttempts(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer server.Close()
	tr, err := NewTransport(server.URL, TransportOptions{Launch: map[string]string{"USTS_ALLOW_CUSTOM_HOST": "1", "USTS_ALLOW_INSECURE_HTTP": "1"}, Network: NetworkOptions{MinRequestInterval: 20 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.CloseIdleConnections()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tr.Get(context.Background(), "/", EffectRead); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 4 {
		t.Fatal(starts)
	}
	for i := 1; i < 4; i++ {
		if starts[i].Sub(starts[i-1]) < 12*time.Millisecond {
			t.Fatal("transport bypassed pacing", starts)
		}
	}
}
func TestInvalidPacingOptions(t *testing.T) {
	for _, d := range []time.Duration{-1, 61 * time.Second} {
		if _, _, err := newHTTPTransport(NetworkOptions{MinRequestInterval: d}); err == nil {
			t.Fatal("invalid interval accepted")
		}
	}
}

func TestTransportPacesRetryAttempts(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		starts = append(starts, time.Now())
		attempt := len(starts)
		mu.Unlock()
		if attempt == 1 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	tr := localTransport(t, server, TransportOptions{Network: NetworkOptions{MinRequestInterval: 30 * time.Millisecond}, Sleep: func(context.Context, time.Duration) error { return nil }})
	if _, err := tr.Get(context.Background(), "/", EffectRead); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 2 || starts[1].Sub(starts[0]) < 20*time.Millisecond {
		t.Fatalf("unpaced retry: %v", starts)
	}
}
