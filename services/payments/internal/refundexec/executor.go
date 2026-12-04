package refundexec

// Refund executor (GP-204 admin adapter): scans PENDING intents in
// refund_requests → calls the Courier admin-plane refund endpoint (payment
// v1.2 /v1/payments/admin/orders/{id}/refund) → maps the outcome to EXECUTED
// / REJECTED; transient failures stay PENDING for retry next round.
//
// Orthogonal to the order state machine (payment.md "admin plane"): Courier
// only registers the reversal fact and never changes the order status;
// EXECUTED/REJECTED and the amount-reversal semantics belong to this service
// (the integrator side). Idempotency is backed by UNIQUE(order, action) on
// both sides: Courier returns the existing entry for a duplicate
// registration, and this side's status transition condition status='PENDING'
// prevents concurrent overwrites of a terminal state.
//
// Deterministic vs transient: 4xx business rejections (order not found /
// unpaid / amount exceeds what was paid) set REJECTED with no more retries;
// 401 with credentials unconfigured, 5xx and network failures are transient
// and stay PENDING — once credentials are configured execution starts next
// round, so a misconfiguration never permanently rejects a refund.

import (
	"context"
	"errors"
	"time"

	"github.com/tappi/tappi/services/payments/courier"
	"github.com/tappi/tappi/services/payments/internal/courierscope"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Execution states (RefundResponse.Execution values; refund_requests.status
// is the persistent state).
const (
	Executed = "executed"
	Rejected = "rejected"
	Pending  = "pending"
)

// Executor PENDING refunds → Courier admin-plane execution loop.
type Executor struct {
	db         *model.OrderProjectionModel
	courier    *courier.Client
	scope      *courierscope.Client
	couponDB   *model.CouponModel
	adminToken string
	interval   time.Duration
}

// NewExecutor builds the executor; an empty adminToken or any missing
// dependency = the admin plane is not wired up, returns nil (the caller does
// not start it and CreateRefund leaves pending — fail-closed, never fakes
// success; once credentials are configured a restart picks up execution).
// Same convention as AnalyticsRelay/NotifyRelay nil=no-op.
// couponDB enables the GP-305 refund give-back (after EXECUTED the order's
// coupons return to claimed); nil = the give-back is a no-op.
func NewExecutor(db *model.OrderProjectionModel, c *courier.Client, scope *courierscope.Client, couponDB *model.CouponModel, adminToken string, interval time.Duration) *Executor {
	if adminToken == "" || db == nil || c == nil || scope == nil {
		return nil
	}
	if interval <= 0 {
		interval = time.Minute
	}
	return &Executor{db: db, courier: c, scope: scope, couponDB: couponDB, adminToken: adminToken, interval: interval}
}

// ExecuteOne executes one PENDING refund intent; returns the execution state.
// Transient failure stays PENDING, deterministic rejection sets REJECTED,
// accepted registration sets EXECUTED. Idempotent: a missing intent or an
// already terminal state = no-op (returns the current state).
func (e *Executor) ExecuteOne(orderId, action string) string {
	if e == nil {
		return Pending
	}
	rf, err := e.db.GetRefund(orderId, action)
	if err != nil {
		if errors.Is(err, model.ErrRefundRequestNotFound) {
			return Pending
		}
		logx.Errorf("refund exec get %s/%s: %v", orderId, action, err)
		return Pending
	}
	if rf.Status != model.RefundStatusPending {
		return statusOf(rf.Status) // terminal-state idempotency
	}
	// The refund's Courier scope resolves by the game the order belongs to (the
	// projection is a fact copy, game ownership comes from here; never send the
	// spawn game id as a Courier scope).
	row, err := e.db.Get(orderId)
	if err != nil {
		logx.Errorf("refund exec order %s: %v", orderId, err)
		return Pending // projection unreadable for now → stay PENDING for retry
	}
	sc, err := e.scope.Resolve(row.GameId)
	if err != nil {
		logx.Errorf("refund exec scope game=%s: %v", row.GameId, err)
		return Pending // unmapped/adapter unreachable → transient, stay PENDING
	}
	if _, err := e.courier.AdminRefund(sc.CourierGameId, sc.Env, e.adminToken, orderId, action, rf.AmountCents, rf.Reason); err != nil {
		if permanent(err) {
			note := rejectNote(err)
			if err2 := e.db.MarkRefundRejected(orderId, action, note); err2 != nil {
				logx.Errorf("refund exec mark rejected %s/%s: %v", orderId, action, err2)
			}
			logx.Errorf("refund exec rejected %s/%s: %s", orderId, action, note)
			return Rejected
		}
		logx.Errorf("refund exec transient %s/%s: %v", orderId, action, err)
		return Pending
	}
	if err := e.db.MarkRefundExecuted(orderId, action); err != nil {
		logx.Errorf("refund exec mark executed %s/%s: %v", orderId, action, err)
	} else if e.couponDB != nil {
		// GP-305 refund give-back: after EXECUTED the order's used/locked coupons
		// return to claimed (idempotent, one statement on the same DB —
		// MarkRefundExecuted just succeeded so the DB is reachable; on failure
		// only log; same best-effort convention as the delivery MarkDelivered
		// callback).
		if err := e.couponDB.ReturnCouponsByOrder(orderId); err != nil {
			logx.Errorf("refund exec return coupons order=%s: %v", orderId, err)
		}
	}
	return Executed
}

// RunOnce scans one round of PENDING intents and executes each; returns
// (attempted, executed).
func (e *Executor) RunOnce() (attempted, executed int) {
	if e == nil {
		return 0, 0
	}
	rows, err := e.db.ListRefunds(model.RefundStatusPending, 50)
	if err != nil {
		logx.Errorf("refund exec scan failed: %v", err)
		return 0, 0
	}
	for _, r := range rows {
		attempted++
		if e.ExecuteOne(r.OrderId, r.Action) == Executed {
			executed++
		}
	}
	return attempted, executed
}

// Run periodic execution loop; exits when ctx is cancelled (process signal
// face, shared with delivery recovery).
func (e *Executor) Run(ctx context.Context) {
	if e == nil {
		return
	}
	ticker := time.NewTicker(e.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if attempted, executed := e.RunOnce(); attempted > 0 {
				logx.Infof("refund exec: attempted=%d executed=%d", attempted, executed)
			}
		}
	}
}

// permanent reports the **deterministic** rejections of the Courier admin-plane
// refund endpoint (retrying is futile): COMMON_INVALID_ARGUMENT (400 amount
// semantics) / PAYMENT_ORDER_NOT_FOUND (404) / PAYMENT_ORDER_STATE (409
// unpaid). Everything else (401 credentials unconfigured, 5xx, network) is
// transient and stays PENDING — 401 means configuration is not ready yet and
// execution can proceed once configured, so a misconfiguration never
// permanently rejects.
func permanent(err error) bool {
	var ae *courier.APIError
	if !errors.As(err, &ae) {
		return false
	}
	switch ae.Code {
	case "COMMON_INVALID_ARGUMENT", "PAYMENT_ORDER_NOT_FOUND", "PAYMENT_ORDER_STATE":
		return true
	}
	return false
}

// rejectNote extracts the Courier rejection reason (error code + message)
// into the note for the audit trail.
func rejectNote(err error) string {
	var ae *courier.APIError
	if errors.As(err, &ae) {
		return "courier rejected: " + ae.Code + " " + ae.Message
	}
	return "courier rejected: " + err.Error()
}

// statusOf maps the persistent state to the execution state (terminal states
// idempotently return the current state).
func statusOf(status string) string {
	switch status {
	case model.RefundStatusExecuted:
		return Executed
	case model.RefundStatusRejected:
		return Rejected
	default:
		return Pending
	}
}
