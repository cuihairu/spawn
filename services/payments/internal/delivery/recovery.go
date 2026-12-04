package delivery

// GP-203 scheduled recovery: scans the delivery ledger for due pending/failed
// rows and redelivers. The ledger persists in SQLite/MySQL, so after a process
// restart a new instance keeps scanning (restart recovery), with no in-memory
// dependency. Aligned with teller.Reconcile semantics: delivery is idempotent,
// recovery redelivery never delivers twice.

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Recovery stuck-order recovery loop.
type Recovery struct {
	db       *model.DeliveryModel
	dispatch *Dispatcher
	interval time.Duration
}

// NewRecovery builds the recovery loop; interval <= 0 defaults to 1 minute.
func NewRecovery(db *model.DeliveryModel, dispatch *Dispatcher, interval time.Duration) *Recovery {
	if interval <= 0 {
		interval = time.Minute
	}
	return &Recovery{db: db, dispatch: dispatch, interval: interval}
}

// RecoverOnce scans one round of due ledger rows and redelivers each; returns
// (attempted, delivered).
func (r *Recovery) RecoverOnce(ctx context.Context) (attempted, delivered int) {
	rows, err := r.db.ListRetry(nowUTC(), 100)
	if err != nil {
		logx.Errorf("delivery recovery scan failed: %v", err)
		return 0, 0
	}
	for _, row := range rows {
		attempted++
		err := r.dispatch.Dispatch(ctx, Instruction{
			OrderId:     row.OrderId,
			AccountId:   row.AccountId,
			SkuId:       row.SkuId,
			ProductId:   row.ProductId,
			Form:        row.Form,
			AmountCents: row.AmountCents,
			Currency:    row.Currency,
		})
		if err != nil {
			logx.Errorf("delivery recovery order=%s failed: %v", row.OrderId, err)
			continue
		}
		delivered++
	}
	return attempted, delivered
}

// Run periodic recovery loop; exits when ctx is cancelled (process signal face).
func (r *Recovery) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if attempted, delivered := r.RecoverOnce(ctx); attempted > 0 {
				logx.Infof("delivery recovery: attempted=%d delivered=%d", attempted, delivered)
			}
		}
	}
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}
