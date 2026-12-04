// Package promoprune GP-403 channel click archiving: periodically purge expired or
// over-capacity promo_clicks.
//
// Promo clicks (/promo/resolve registers a click, /promo/download-click counts) each
// land in promo_clicks and are appended long term — click records only matter for
// registrations inside the attribution window, and keeping expired ones just widens
// the report scan scope. This package trims by time retention window + capacity cap,
// on the same cadence as outbox pruning (process signal ctx; per-round errors are only
// logged and retried on the next round).
package promoprune

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"

	"github.com/zeromicro/go-zero/core/logx"
)

// Pruner is the pruning loop: trims promo_clicks by retention window cutoff and capacity cap.
type Pruner struct {
	svcCtx    *svc.ServiceContext
	retention time.Duration
	maxRows   int64
	interval  time.Duration
}

// NewPruner constructs the pruning loop; interval <= 0 takes 6 hours (pruning is
// not a realtime requirement).
// retention <= 0 disables time-based pruning; maxRows <= 0 disables capacity trimming.
func NewPruner(svcCtx *svc.ServiceContext, retention time.Duration, maxRows int64, interval time.Duration) *Pruner {
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	return &Pruner{svcCtx: svcCtx, retention: retention, maxRows: maxRows, interval: interval}
}

// PruneOnce runs one round of pruning and returns the number of rows deleted.
// cutoff = now - retention (empty means capacity trimming only). Per-round errors
// are only logged (retried on the next round, the loop does not exit).
func (p *Pruner) PruneOnce(ctx context.Context) int64 {
	l := logx.WithContext(ctx)
	var cutoff string
	if p.retention > 0 {
		cutoff = time.Now().UTC().Add(-p.retention).Format(time.RFC3339)
	}
	deleted, err := p.svcCtx.AdminRepository.PrunePromoClicks(cutoff, p.maxRows)
	if err != nil {
		l.Errorf("promoprune failed: %v", err)
		return 0
	}
	if deleted > 0 {
		l.Infof("promoprune: deleted=%d clicks", deleted)
	}
	return deleted
}

// Run prunes periodically, exiting on ctx cancellation (process signal context, same as openscan).
func (p *Pruner) Run(ctx context.Context) {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.PruneOnce(ctx)
		}
	}
}
