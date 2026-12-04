package couponrec

// GP-305 timeout release scan: after an order locks coupons (locked), if the
// order never reaches PAID in time (the player abandons payment, a process
// restart loses context, etc.), the coupons stay stuck in locked forever. This
// scan conditionally UPDATEs coupons whose locked_at is older than TTL back to
// claimed (clearing locked_order_id/locked_at); coupons already redeemed at
// PAID are in used state and are not matched (condition status=locked), so
// only orphan locks are released. Aligned with the delivery.Recovery ticker
// loop; release is an idempotent conditional UPDATE, so restart recovery never
// releases twice.

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Release timeout release loop.
type Release struct {
	db       *model.CouponModel
	interval time.Duration
	ttl      time.Duration
}

// NewRelease builds the release loop; ttl/interval <= 0 use defaults
// (1h / 5min).
func NewRelease(db *model.CouponModel, ttl, interval time.Duration) *Release {
	if ttl <= 0 {
		ttl = time.Hour
	}
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	return &Release{db: db, interval: interval, ttl: ttl}
}

// ReleaseOnce runs one round of expired locked-coupon release; olderThan =
// now - TTL. Returns the released count and their order ids (for audit/
// reconciliation logs).
func (r *Release) ReleaseOnce(ctx context.Context, now time.Time) (released int, orderIDs []string) {
	olderThan := now.Add(-r.ttl).Format(time.RFC3339)
	released, orderIDs, err := r.db.ReleaseExpiredLocked(olderThan)
	if err != nil {
		logx.Errorf("coupon release scan failed: %v", err)
		return 0, nil
	}
	return released, orderIDs
}

// Run periodic release loop; exits when ctx is cancelled (process signal face).
func (r *Release) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if released, orders := r.ReleaseOnce(ctx, time.Now().UTC()); released > 0 {
				logx.Infof("coupon release: released=%d orders=%v", released, orders)
			}
		}
	}
}
