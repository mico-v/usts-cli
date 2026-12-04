package config

import (
	"testing"
	"time"
)

func TestNetworkSettings(t *testing.T) {
	for _, tt := range []struct {
		concurrency, interval string
		limit                 int
		delay                 time.Duration
		invalid               bool
	}{
		{"", "", 0, 0, false}, {"4", "3000", 4, 3 * time.Second, false}, {"32", "60000", 32, time.Minute, false}, {"1", "0", 1, 0, false},
		{"0", "", 0, 0, true}, {"33", "", 0, 0, true}, {"1.2", "", 0, 0, true}, {"", "-1", 0, 0, true}, {"", "60001", 0, 0, true}, {"", "NaN", 0, 0, true},
	} {
		t.Run(tt.concurrency+"/"+tt.interval, func(t *testing.T) {
			r := Runtime{Values: map[string]string{"USTS_HTTP_CONCURRENCY": tt.concurrency, "USTS_REQUEST_INTERVAL_MS": tt.interval}}
			c, d, err := r.NetworkSettings()
			if (err != nil) != tt.invalid {
				t.Fatal(c, d, err)
			}
			if !tt.invalid && (c != tt.limit || d != tt.delay) {
				t.Fatal(c, d)
			}
		})
	}
}
