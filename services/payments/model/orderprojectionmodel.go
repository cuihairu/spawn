package model

// GP-204 order read-only projection + audit + refund/correction admin adapter.
//
// The projection is a fact copy keyed by order id (integration design §3.1:
// the Spawn admin reads order facts through the read-only projection); status
// always comes from Courier reports (order placement snapshot CREATED /
// channel callback PAID / delivery dispatch DELIVERED), and this service
// **does not maintain an independently advancing second state machine**.
// Courier has no global order HTTP admin API (research §4 boundary 6), so
// operations queries/searches go through this projection. Refund/correction
// is the admin adapter seam: register the PENDING intent + status mapping;
// execution awaits the Courier refund endpoint (proposal) integration,
// **assuming nothing about its existence and never faking execution success**.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrOrderProjectionNotFound = errors.New("order projection not found")
	ErrRefundRequestNotFound   = errors.New("refund request not found")
)

// OrderProjection is the order fact copy (status = the value reported by
// Courier, not advanced by this service). PartnerId is the merchant
// attribution (fixed at order placement from the server-side product
// snapshot; reconciliation aggregates by merchant).
type OrderProjection struct {
	OrderId     string `json:"order_id"`
	GameId      string `json:"game_id"`
	PartnerId   int64  `json:"partner_id"`
	AccountId   string `json:"account_id"`
	SkuId       string `json:"sku_id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	// DiscountCents is the discount borne (GP-305 coupon discount: computed
	// server-side from the coupon quote at order placement, offsetting the
	// GP-205 revenue-share base split_base = paid − discount − refunds;
	// what Courier collects is still the list price, the discount lives in
	// our ledger)
	DiscountCents int64 `json:"discount_cents"`
	// BaseQuantity is the base purchase quantity (fixed at order placement
	// from server-side product configuration; the base amount GP-302
	// multiplies for bonuses; later product changes do not alter old orders)
	BaseQuantity int64  `json:"base_quantity"`
	Currency     string `json:"currency"`
	Status       string `json:"status"`
	PaidAt       string `json:"paid_at"`
	DeliveredAt  string `json:"delivered_at"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// OrderAuditLog audits operations queries/refund actions (GP-004 model:
// actor/action/resource/detail).
type OrderAuditLog struct {
	Id        int64  `json:"id"`
	OrderId   string `json:"order_id"`
	ActorId   int64  `json:"actor_id"`
	ActorRole string `json:"actor_role"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	Ip        string `json:"ip"`
	CreatedAt string `json:"created_at"`
}

// RefundRequest is a refund/correction intent (admin adapter; execution awaits the Courier refund endpoint).
type RefundRequest struct {
	Id          int64  `json:"id"`
	OrderId     string `json:"order_id"`
	Action      string `json:"action"` // REFUND / CORRECTION
	AmountCents int64  `json:"amount_cents"`
	Reason      string `json:"reason"`
	Status      string `json:"status"` // PENDING / EXECUTED / REJECTED (status mapping)
	Note        string `json:"note"`
	CreatedBy   int64  `json:"created_by"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// Refund intent statuses (mapping: PENDING → executor → EXECUTED/REJECTED;
// the executor is the Courier refund endpoint proposal and stays PENDING
// until integrated — no faked success).
const (
	RefundStatusPending  = "PENDING"
	RefundStatusExecuted = "EXECUTED"
	RefundStatusRejected = "REJECTED"
	RefundActionRefund   = "REFUND"
	RefundActionCorrect  = "CORRECTION"
)

const projectionColumns = "order_id, game_id, partner_id, account_id, sku_id, product_id, form, amount_cents, discount_cents, base_quantity, currency, status, paid_at, delivered_at, created_at, updated_at"

func scanProjection(p *OrderProjection) []any {
	return []any{&p.OrderId, &p.GameId, &p.PartnerId, &p.AccountId, &p.SkuId, &p.ProductId, &p.Form,
		&p.AmountCents, &p.DiscountCents, &p.BaseQuantity, &p.Currency, &p.Status, &p.PaidAt, &p.DeliveredAt, &p.CreatedAt, &p.UpdatedAt}
}

// OrderProjectionModel is the projection/audit/refund data access.
type OrderProjectionModel struct {
	db *sql.DB
}

func NewOrderProjectionModel(db *sql.DB) *OrderProjectionModel {
	return &OrderProjectionModel{db: db}
}

func (m *OrderProjectionModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS order_projection (
				order_id VARCHAR(128) PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				partner_id INTEGER NOT NULL DEFAULT 0,
				account_id VARCHAR(128) NOT NULL DEFAULT '',
				sku_id VARCHAR(64) NOT NULL DEFAULT '',
				product_id VARCHAR(128) NOT NULL DEFAULT '',
				form VARCHAR(32) NOT NULL DEFAULT '',
				amount_cents INTEGER NOT NULL DEFAULT 0,
				discount_cents INTEGER NOT NULL DEFAULT 0,
				base_quantity INTEGER NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL,
				paid_at VARCHAR(32) NOT NULL DEFAULT '',
				delivered_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS order_projection (
				order_id VARCHAR(128) PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				partner_id BIGINT NOT NULL DEFAULT 0,
				account_id VARCHAR(128) NOT NULL DEFAULT '',
				sku_id VARCHAR(64) NOT NULL DEFAULT '',
				product_id VARCHAR(128) NOT NULL DEFAULT '',
				form VARCHAR(32) NOT NULL DEFAULT '',
				amount_cents BIGINT NOT NULL DEFAULT 0,
				discount_cents BIGINT NOT NULL DEFAULT 0,
				base_quantity BIGINT NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL,
				paid_at VARCHAR(32) NOT NULL DEFAULT '',
				delivered_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				KEY idx_projection_game_status (game_id, status),
				KEY idx_projection_account (account_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS order_audit_logs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				order_id VARCHAR(128) NOT NULL DEFAULT '',
				actor_id INTEGER NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				detail VARCHAR(1024) NOT NULL DEFAULT '',
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS order_audit_logs (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				order_id VARCHAR(128) NOT NULL DEFAULT '',
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				detail VARCHAR(1024) NOT NULL DEFAULT '',
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				KEY idx_audit_order (order_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS refund_requests (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				order_id VARCHAR(128) NOT NULL,
				action VARCHAR(32) NOT NULL,
				amount_cents INTEGER NOT NULL DEFAULT 0,
				reason VARCHAR(512) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'PENDING',
				note VARCHAR(512) NOT NULL DEFAULT '',
				created_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE (order_id, action)
			)`,
			`CREATE TABLE IF NOT EXISTS refund_requests (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				order_id VARCHAR(128) NOT NULL,
				action VARCHAR(32) NOT NULL,
				amount_cents BIGINT NOT NULL DEFAULT 0,
				reason VARCHAR(512) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'PENDING',
				note VARCHAR(512) NOT NULL DEFAULT '',
				created_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_refund_order_action (order_id, action)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create order projection tables (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

// UpsertFromOrder persists the order snapshot (from CREATED; idempotent).
func (m *OrderProjectionModel) UpsertFromOrder(p *OrderProjection) error {
	now := nowUTC()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	_, err := m.db.Exec(
		`INSERT INTO order_projection (order_id, game_id, partner_id, account_id, sku_id, product_id, form, amount_cents, discount_cents, base_quantity, currency, status, paid_at, delivered_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(order_id) DO UPDATE SET status = excluded.status, paid_at = excluded.paid_at, delivered_at = excluded.delivered_at, updated_at = excluded.updated_at`,
		p.OrderId, p.GameId, p.PartnerId, p.AccountId, p.SkuId, p.ProductId, p.Form, p.AmountCents,
		p.DiscountCents, p.BaseQuantity, p.Currency, p.Status, p.PaidAt, p.DeliveredAt, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			// MySQL fallback (ON CONFLICT is SQLite syntax)
			_, err2 := m.db.Exec(
				`INSERT INTO order_projection (order_id, game_id, partner_id, account_id, sku_id, product_id, form, amount_cents, discount_cents, base_quantity, currency, status, paid_at, delivered_at, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON DUPLICATE KEY UPDATE status = VALUES(status), paid_at = VALUES(paid_at), delivered_at = VALUES(delivered_at), updated_at = VALUES(updated_at)`,
				p.OrderId, p.GameId, p.PartnerId, p.AccountId, p.SkuId, p.ProductId, p.Form, p.AmountCents,
				p.DiscountCents, p.BaseQuantity, p.Currency, p.Status, p.PaidAt, p.DeliveredAt, p.CreatedAt, p.UpdatedAt,
			)
			return err2
		}
		return err
	}
	return nil
}

// MarkPaid records PAID from the callback (the status value comes from Courier,
// not advanced by this service).
func (m *OrderProjectionModel) MarkPaid(orderID, paidAt string) error {
	_, err := m.db.Exec(
		`UPDATE order_projection SET status = 'PAID', paid_at = ?, updated_at = ? WHERE order_id = ?`,
		paidAt, nowUTC(), orderID,
	)
	return err
}

// MarkDelivered records DELIVERED on successful delivery dispatch.
func (m *OrderProjectionModel) MarkDelivered(orderID, deliveredAt string) error {
	_, err := m.db.Exec(
		`UPDATE order_projection SET status = 'DELIVERED', delivered_at = ?, updated_at = ? WHERE order_id = ?`,
		deliveredAt, nowUTC(), orderID,
	)
	return err
}

// GP-303 first/cumulative purchase policy (same source as the GP-205 paid
// policy, but CLOSED semantics may include refund closures, so cumulative
// purchase does not count CLOSED as paid — refunds are offset separately
// via refund_requests, avoiding double counting): PAID/DELIVERED are valid
// top-up orders.

// HasEarlierPaidOrder decides first purchase: whether the account already has
// an earlier PAID/DELIVERED order for this game (excluding the current order
// itself — it was just counted by MarkPaid). No earlier order → the current
// one is the first purchase.
func (m *OrderProjectionModel) HasEarlierPaidOrder(accountID, gameID, excludeOrderID string) (bool, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(1) FROM order_projection
		 WHERE account_id = ? AND game_id = ? AND status IN ('PAID','DELIVERED') AND order_id != ?`,
		accountID, gameID, excludeOrderID,
	).Scan(&n)
	return n > 0, err
}

// AccountGameNetCents is the cumulative net amount: the paid total of the
// account's PAID/DELIVERED orders for this game minus the EXECUTED refund
// total (refunds aggregated via refund_requests⋈order_projection by
// account + game).
func (m *OrderProjectionModel) AccountGameNetCents(accountID, gameID string) (int64, error) {
	var paid, refunded int64
	err := m.db.QueryRow(
		`SELECT COALESCE(SUM(amount_cents),0) FROM order_projection
		 WHERE account_id = ? AND game_id = ? AND status IN ('PAID','DELIVERED')`,
		accountID, gameID,
	).Scan(&paid)
	if err != nil {
		return 0, err
	}
	err = m.db.QueryRow(
		`SELECT COALESCE(SUM(r.amount_cents),0) FROM refund_requests r
		 JOIN order_projection p ON p.order_id = r.order_id
		 WHERE p.account_id = ? AND p.game_id = ? AND r.status = 'EXECUTED'`,
		accountID, gameID,
	).Scan(&refunded)
	if err != nil {
		return 0, err
	}
	return paid - refunded, nil
}

func (m *OrderProjectionModel) Get(orderID string) (*OrderProjection, error) {
	var p OrderProjection
	err := m.db.QueryRow(`SELECT `+projectionColumns+` FROM order_projection WHERE order_id = ?`, orderID).
		Scan(scanProjection(&p)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderProjectionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ListByQuery is the operations search (projection fact copy; filter/pagination bounded).
func (m *OrderProjectionModel) ListByQuery(gameId, status, accountId string, limit, offset int) ([]*OrderProjection, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := fmt.Sprintf(`SELECT %s FROM order_projection WHERE 1=1`, projectionColumns)
	args := []any{}
	if gameId != "" {
		q += ` AND game_id = ?`
		args = append(args, gameId)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	if accountId != "" {
		q += ` AND account_id = ?`
		args = append(args, accountId)
	}
	q += fmt.Sprintf(` ORDER BY updated_at DESC LIMIT %d OFFSET %d`, limit, offset)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*OrderProjection, 0, limit)
	for rows.Next() {
		var p OrderProjection
		if err := rows.Scan(scanProjection(&p)...); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// LogAudit writes an operation audit (admin actions such as order queries/refund requests).
func (m *OrderProjectionModel) LogAudit(log *OrderAuditLog) error {
	_, err := m.db.Exec(
		`INSERT INTO order_audit_logs (order_id, actor_id, actor_role, action, detail, ip, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		log.OrderId, log.ActorId, log.ActorRole, log.Action, log.Detail, log.Ip, nowUTC(),
	)
	return err
}

// ListAudit lists audit entries (empty orderId = all, bounded).
func (m *OrderProjectionModel) ListAudit(orderId string, limit int) ([]*OrderAuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, order_id, actor_id, actor_role, action, detail, ip, created_at FROM order_audit_logs WHERE 1=1`
	args := []any{}
	if orderId != "" {
		q += ` AND order_id = ?`
		args = append(args, orderId)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*OrderAuditLog, 0, limit)
	for rows.Next() {
		var a OrderAuditLog
		if err := rows.Scan(&a.Id, &a.OrderId, &a.ActorId, &a.ActorRole, &a.Action, &a.Detail, &a.Ip, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// CreateRefund registers a refund/correction intent (admin adapter seam;
// unique per order + action).
func (m *OrderProjectionModel) CreateRefund(r *RefundRequest) error {
	now := nowUTC()
	r.CreatedAt, r.UpdatedAt = now, now
	_, err := m.db.Exec(
		`INSERT INTO refund_requests (order_id, action, amount_cents, reason, status, note, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.OrderId, r.Action, r.AmountCents, r.Reason, r.Status, r.Note, r.CreatedBy, now, now,
	)
	return err
}

// MarkRefundExecuted sets EXECUTED by the refund executor (called after the
// Courier admin refund endpoint accepts the registration; idempotency red line:
// only PENDING may transition, terminal states are never overwritten).
// Staying PENDING = execution undecided (transient failure retry / not yet
// wired), no faked success.
func (m *OrderProjectionModel) MarkRefundExecuted(orderId, action string) error {
	_, err := m.db.Exec(
		`UPDATE refund_requests SET status = 'EXECUTED', note = ?, updated_at = ? WHERE order_id = ? AND action = ? AND status = 'PENDING'`,
		"执行完成", nowUTC(), orderId, action, // i18n-keep
	)
	return err
}

// MarkRefundRejected sets REJECTED by the refund executor (Courier's
// deterministic rejections: order not found / unpaid / amount exceeds paid;
// retrying is pointless). reason records the rejection fact (e.g. the
// Courier error code).
func (m *OrderProjectionModel) MarkRefundRejected(orderId, action, reason string) error {
	_, err := m.db.Exec(
		`UPDATE refund_requests SET status = 'REJECTED', note = ?, updated_at = ? WHERE order_id = ? AND action = ? AND status = 'PENDING'`,
		reason, nowUTC(), orderId, action,
	)
	return err
}

func (m *OrderProjectionModel) GetRefund(orderId, action string) (*RefundRequest, error) {
	var r RefundRequest
	err := m.db.QueryRow(
		`SELECT id, order_id, action, amount_cents, reason, status, note, created_by, created_at, updated_at FROM refund_requests WHERE order_id = ? AND action = ?`,
		orderId, action,
	).Scan(&r.Id, &r.OrderId, &r.Action, &r.AmountCents, &r.Reason, &r.Status, &r.Note, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRefundRequestNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListRefunds lists refund intents (filterable by status, bounded).
func (m *OrderProjectionModel) ListRefunds(status string, limit int) ([]*RefundRequest, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, order_id, action, amount_cents, reason, status, note, created_by, created_at, updated_at FROM refund_requests WHERE 1=1`
	args := []any{}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*RefundRequest, 0, limit)
	for rows.Next() {
		var r RefundRequest
		if err := rows.Scan(&r.Id, &r.OrderId, &r.Action, &r.AmountCents, &r.Reason, &r.Status, &r.Note, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}
