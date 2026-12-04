package notify

// GP-306/401 periodic business notification redelivery (Relay): scan due pending
// rows in notify_outbox and redeliver them to community. The outbox persists in
// SQLite/MySQL, so after a process restart the new instance resumes scanning
// (restart recovery); redelivery safety is guaranteed by the community-side
// UNIQUE(user_id, actor_id, type, target_id) dedup (already-notified users are
// IGNOREd, only missing users are backfilled, no duplicate inbox messages).
// Exponential backoff (capped at 6 minutes); when retries are exhausted the row
// is marked dropped for the record; terminal rows are pruned after the retention
// window.

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Relay is the outbox redelivery loop.
type Relay struct {
	outbox      *model.NotifyOutboxModel
	client      *publisher // concrete client (post is the low-level delivery); NewRelay returns nil for noop
	maxAttempts int
	retention   time.Duration
	interval    time.Duration
}

// NewRelay builds the redelivery loop; a nil outbox or a non-enabled client
// (noop) returns nil (callers do not start scanning). interval is the scan period.
func NewRelay(outbox *model.NotifyOutboxModel, c Publisher, interval time.Duration, maxAttempts int, retention time.Duration) *Relay {
	cc, ok := c.(*publisher)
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

// RelayOnce scans one round of due pending rows and redelivers each one;
// returns (attempted, delivered).
func (r *Relay) RelayOnce(ctx context.Context) (attempted, delivered int) {
	if r == nil || r.outbox == nil {
		return 0, 0
	}
	rows, err := r.outbox.ListRetry(nowUTC(), 100)
	if err != nil {
		logx.Errorf("notify relay scan failed: %v", err)
		return 0, 0
	}
	for _, row := range rows {
		attempted++
		if err := r.client.post([]byte(row.Payload)); err != nil {
			logx.Errorf("notify relay event=%s type=%s: %v", row.NotifyKey, row.NotifyType, err)
			attempts := row.Attempts + 1
			if attempts >= r.maxAttempts {
				if err2 := r.outbox.MarkDropped(row.NotifyKey, attempts, truncate(err.Error(), 500)); err2 != nil {
					logx.Errorf("notify relay event=%s mark dropped: %v", row.NotifyKey, err2)
				}
			} else {
				mult := attempts
				if mult > 6 {
					mult = 6
				}
				next := time.Now().UTC().Add(time.Minute * time.Duration(mult)).Format(time.RFC3339Nano)
				if err2 := r.outbox.MarkFailed(row.NotifyKey, attempts, truncate(err.Error(), 500), next); err2 != nil {
					logx.Errorf("notify relay event=%s mark failed: %v", row.NotifyKey, err2)
				}
			}
			continue
		}
		delivered++
		if err := r.outbox.MarkDelivered(row.NotifyKey, nowUTC()); err != nil {
			logx.Errorf("notify relay event=%s mark delivered: %v", row.NotifyKey, err)
		}
	}
	return attempted, delivered
}

// Run is the periodic redelivery loop; it exits when ctx is cancelled (process
// signal surface); each round also prunes terminal rows.
func (r *Relay) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if attempted, delivered := r.RelayOnce(ctx); attempted > 0 {
				logx.Infof("notify relay: attempted=%d delivered=%d", attempted, delivered)
			}
			cutoff := time.Now().UTC().Add(-r.retention).Format(time.RFC3339)
			if n, err := r.outbox.Prune(cutoff); err != nil {
				logx.Errorf("notify relay prune: %v", err)
			} else if n > 0 {
				logx.Infof("notify relay pruned %d rows", n)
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
