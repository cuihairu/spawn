// Package promoattr GP-403 channel-attribution outbox periodic retry (Relay):
// scans due pending rows in the outbox and re-sends the attribution resolution
// to game-catalog (/internal/promo/clicks/:id/resolve). The outbox persists in
// SQLite/MySQL, so a new instance keeps scanning after a process restart
// (restart recovery) with no in-memory dependency; retry safety is guaranteed
// by game-catalog anchoring its verdict on the original registered_at and an
// idempotent user_id write-back (one click, one attribution). Exponential
// backoff (capped at 6 minutes); once retries are exhausted the row is marked
// dropped for traceability; terminal rows are cleaned up after the retention
// window.
package promoattr

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/user-service/internal/integration"
	"github.com/tappi/tappi/services/user-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Relay is the attribution outbox retry loop.
type Relay struct {
	outbox      *model.PromoAttrOutboxModel
	client      *integration.GameCatalogClient
	maxAttempts int
	retention   time.Duration
	interval    time.Duration
}

// NewRelay builds the retry loop; returns nil when the outbox is nil or the
// client is nil so callers do not start scanning. interval is the scan period.
func NewRelay(outbox *model.PromoAttrOutboxModel, client *integration.GameCatalogClient, interval time.Duration, maxAttempts int, retention time.Duration) *Relay {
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

// RelayOnce scans one round of due pending rows and retries each; returns
// (attempted, delivered).
func (r *Relay) RelayOnce(ctx context.Context) (attempted, delivered int) {
	if r == nil || r.outbox == nil {
		return 0, 0
	}
	rows, err := r.outbox.ListRetry(nowUTC(), 100)
	if err != nil {
		logx.Errorf("promo attr relay scan failed: %v", err)
		return 0, 0
	}
	for _, row := range rows {
		attempted++
		// Retries anchor on the original registered_at (deterministic window
		// verdict); the user_id write-back is idempotent.
		if _, err := r.client.ResolvePromoClick(ctx, row.ClickId, row.RegisteredAt, row.UserId); err != nil {
			logx.Errorf("promo attr relay click=%s: %v", row.ClickId, err)
			attempts := row.Attempts + 1
			if attempts >= r.maxAttempts {
				if err2 := r.outbox.MarkDropped(row.AttrKey, attempts, truncate(err.Error(), 500)); err2 != nil {
					logx.Errorf("promo attr relay click=%s mark dropped: %v", row.ClickId, err2)
				}
			} else {
				mult := attempts
				if mult > 6 {
					mult = 6
				}
				next := time.Now().UTC().Add(time.Minute * time.Duration(mult)).Format(time.RFC3339Nano)
				if err2 := r.outbox.MarkFailed(row.AttrKey, attempts, truncate(err.Error(), 500), next); err2 != nil {
					logx.Errorf("promo attr relay click=%s mark failed: %v", row.ClickId, err2)
				}
			}
			continue
		}
		delivered++
		if err := r.outbox.MarkDelivered(row.AttrKey, nowUTC()); err != nil {
			logx.Errorf("promo attr relay click=%s mark delivered: %v", row.ClickId, err)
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
				logx.Infof("promo attr relay: attempted=%d delivered=%d", attempted, delivered)
			}
			cutoff := time.Now().UTC().Add(-r.retention).Format(time.RFC3339)
			if n, err := r.outbox.Prune(cutoff); err != nil {
				logx.Errorf("promo attr relay prune: %v", err)
			} else if n > 0 {
				logx.Infof("promo attr relay pruned %d rows", n)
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

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}
