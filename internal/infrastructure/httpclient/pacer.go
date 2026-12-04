package httpclient

import (
	"context"
	"time"
)

// pacer spaces attempt starts, including retries. Waiting callers do not reserve
// future slots: cancellation cannot leave a long tail of phantom reservations.
type pacer struct {
	turn     chan struct{}
	interval time.Duration
	next     time.Time
}

func newPacer(interval time.Duration) *pacer {
	if interval <= 0 {
		return nil
	}
	return &pacer{turn: make(chan struct{}, 1), interval: interval}
}

func (p *pacer) wait(ctx context.Context) error {
	if p == nil {
		return ctx.Err()
	}
	select {
	case p.turn <- struct{}{}:
		defer func() { <-p.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if delay := time.Until(p.next); delay > 0 {
		if err := sleepContext(ctx, delay); err != nil {
			return err
		}
	}
	p.next = time.Now().Add(p.interval)
	return nil
}
