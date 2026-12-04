package playeract

// Relay is the scheduled re-delivery loop for the GP-303 player activity report
// outbox: it scans due pending rows and re-delivers them to promotions
// (/internal/player-activity). The outbox persists in SQLite/MySQL, so a fresh
// instance resumes scanning after a restart (restart recovery). Exponential
// backoff (capped at 6 minutes); exhausted attempts mark a row dropped as a
// trace; terminal rows are pruned on the retention window. Safe re-delivery is
// guaranteed by the conditional advance on the promotions side (it only updates
// the newer timestamp, so duplicate reports do not change the decision).

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Relay is the player activity report outbox re-delivery loop.
type Relay struct {
	outbox      *model.ActivityOutboxModel
	client      *Client
	maxAttempts int
	retention   time.Duration
	interval    time.Duration
}

// NewRelay builds the re-delivery loop; a nil outbox or nil client returns nil
// (the caller does not start scanning).
func NewRelay(outbox *model.ActivityOutboxModel, client *Client, interval time.Duration, maxAttempts int, retention time.Duration) *Relay {
	if outbox == nil || client == nil {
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
	return &Relay{outbox: outbox, client: client, maxAttempts: maxAttempts, retention: retention, interval: interval}
}

// RelayOnce scans one round of due pending rows and re-delivers them one by
// one; returns (attempted, delivered).
func (r *Relay) RelayOnce(ctx context.Context) (attempted, delivered int) {
	if r == nil || r.outbox == nil {
		return 0, 0
	}
	rows, err := r.outbox.ListRetry(nowRFC3339(), 100)
	if err != nil {
		logx.Errorf("player activity relay scan failed: %v", err)
		return 0, 0
	}
	for _, row := range rows {
		attempted++
		if err := r.client.Report(ctx, []byte(row.Payload)); err != nil {
			logx.Errorf("player activity relay key=%s: %v", row.ActKey, err)
			attempts := row.Attempts + 1
			if attempts >= r.maxAttempts {
				if err2 := r.outbox.MarkDropped(row.ActKey, attempts, truncate(err.Error(), 500)); err2 != nil {
					logx.Errorf("player activity relay key=%s mark dropped: %v", row.ActKey, err2)
				}
			} else {
				mult := attempts
				if mult > 6 {
					mult = 6
				}
				next := time.Now().UTC().Add(time.Minute * time.Duration(mult)).Format(time.RFC3339Nano)
				if err2 := r.outbox.MarkFailed(row.ActKey, attempts, truncate(err.Error(), 500), next); err2 != nil {
					logx.Errorf("player activity relay key=%s mark failed: %v", row.ActKey, err2)
				}
			}
			continue
		}
		delivered++
		if err := r.outbox.MarkDelivered(row.ActKey, nowRFC3339()); err != nil {
			logx.Errorf("player activity relay key=%s mark delivered: %v", row.ActKey, err)
		}
	}
	return attempted, delivered
}

// Run is the periodic re-delivery loop; cancellation of ctx exits immediately
// (process signal path); each round also prunes terminal rows.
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
				logx.Infof("player activity relay: attempted=%d delivered=%d", attempted, delivered)
			}
			cutoff := time.Now().UTC().Add(-r.retention).Format(time.RFC3339)
			if n, err := r.outbox.Prune(cutoff); err != nil {
				logx.Errorf("player activity relay prune: %v", err)
			} else if n > 0 {
				logx.Infof("player activity relay pruned %d rows", n)
			}
		}
	}
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
