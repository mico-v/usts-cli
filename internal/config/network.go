package config

import (
	"strconv"
	"strings"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

// NetworkSettings only parses configuration, keeping transport construction in
// the composition root. Empty values preserve the transport defaults.
func (r *Runtime) NetworkSettings() (concurrency int, interval time.Duration, err error) {
	if raw := strings.TrimSpace(r.Values["USTS_HTTP_CONCURRENCY"]); raw != "" {
		concurrency, err = strconv.Atoi(raw)
		if err != nil || concurrency < 1 || concurrency > 32 {
			return 0, 0, domain.ConfigError("USTS_HTTP_CONCURRENCY 必须是 1 到 32 的整数")
		}
	}
	if raw := strings.TrimSpace(r.Values["USTS_REQUEST_INTERVAL_MS"]); raw != "" {
		milliseconds, parseErr := strconv.Atoi(raw)
		if parseErr != nil || milliseconds < 0 || milliseconds > 60000 {
			return 0, 0, domain.ConfigError("USTS_REQUEST_INTERVAL_MS 必须是 0 到 60000 的整数")
		}
		interval = time.Duration(milliseconds) * time.Millisecond
	}
	return concurrency, interval, nil
}
