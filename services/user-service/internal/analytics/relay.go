package analytics

// GP-402 fact-event periodic retry (Relay): scans due pending rows in the
// outbox and re-delivers them to the data-panel. The outbox persists in
// SQLite/MySQL, so a new instance keeps scanning after a process restart
// (restart recovery) with no in-memory dependency; the data-panel side is
// idempotent on UNIQUE(event_id), so retries never double-count facts
// (at-least-once). Exponential backoff (capped at 6 minutes); once retries
// are exhausted the row is marked dropped for traceability; terminal rows
// are cleaned up after the retention window.

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/user-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Relay is the outbox retry loop.
type Relay struct {
	outbox      *model.AnalyticsOutboxModel
	client      *client // concrete client (low-level post delivery); NewRelay returns nil for noop
	maxAttempts int
	retention   time.Duration
	interval    time.Duration
}

// NewRelay builds the retry loop; returns nil when the outbox is nil or the
// client is not enabled (noop) so callers do not start scanning. interval is
// the scan period.
func NewRelay(outbox *model.AnalyticsOutboxModel, c Client, interval time.Duration, maxAttempts int, retention time.Duration) *Relay {
	cc, ok := c.(*client)
	if !ok || outbox == nil {
		return nil
	}
	if interval <= 0 {
		interval = time.Minute
	}
	if maxAttempts <= 0 {
		maxAttempts = 10
	}
	if retention <= 0 {
		retention = 7 * 24 * time.Hour
	}
	return &Relay{outbox: outbox, client: cc, maxAttempts: maxAttempts, retention: retention, interval: interval}
}

// RelayOnce scans one round of due pending rows and retries each; returns
// (attempted, delivered).
func (r *Relay) RelayOnce(ctx context.Context) (attempted, delivered int) {
	if r == nil || r.outbox == nil {
		return 0, 0
	}
	rows, err := r.outbox.ListRetry(nowUTC(), 100)
	if err != nil {
		logx.Errorf("analytics relay scan failed: %v", err)
		return 0, 0
	}
	for _, row := range rows {
		attempted++
		if err := r.client.post([]byte(row.Payload)); err != nil {
			logx.Errorf("analytics relay event=%s type=%s: %v", row.EventId, row.EventType, err)
			attempts := row.Attempts + 1
			if attempts >= r.maxAttempts {
				if err2 := r.outbox.MarkDropped(row.EventId, attempts, truncate(err.Error(), 500)); err2 != nil {
					logx.Errorf("analytics relay event=%s mark dropped: %v", row.EventId, err2)
				}
			} else {
				mult := attempts
				if mult > 6 {
					mult = 6
				}
				next := time.Now().UTC().Add(time.Minute * time.Duration(mult)).Format(time.RFC3339Nano)
				if err2 := r.outbox.MarkFailed(row.EventId, attempts, truncate(err.Error(), 500), next); err2 != nil {
					logx.Errorf("analytics relay event=%s mark failed: %v", row.EventId, err2)
				}
			}
			continue
		}
		delivered++
		if err := r.outbox.MarkDelivered(row.EventId, nowUTC()); err != nil {
			logx.Errorf("analytics relay event=%s mark delivered: %v", row.EventId, err)
		}
	}
	return attempted, delivered
}

// Run is the periodic retry loop; it exits when ctx is canceled (process
// signal plane) and prunes terminal rows each round.
func (r *Relay) Run(ctx context.Context) {
	if r == nil {
		return
	}
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if attempted, delivered := r.RelayOnce(ctx); attempted > 0 {
				logx.Infof("analytics relay: attempted=%d delivered=%d", attempted, delivered)
			}
			cutoff := time.Now().UTC().Add(-r.retention).Format(time.RFC3339)
			if n, err := r.outbox.Prune(cutoff); err != nil {
				logx.Errorf("analytics relay prune: %v", err)
			} else if n > 0 {
				logx.Infof("analytics relay pruned %d rows", n)
			}
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
