package model

// GP-205 minimal vendor statement: aggregate paid/discount-borne/refund offsets
// by merchant from the read-only projection (order_projection fact replica),
// compute the contract split base and difference; manual confirmation first,
// CSV export, **no automatic payout** (F23).
//
// The source of truth remains the Courier teller (design §3.1 single source of
// transaction truth); this service does not bypass the contract: the projection
// is driven by callbacks/delivery reports (no active pull, may lag behind
// Courier facts; reconciliation walkthrough tracked in GP-206). Discount
// bearing is wired in (GP-305 coupon discount ledger coupon_order_links,
// 1dab81a); refund offsets only count EXECUTED (executor wired in 6176ea1;
// refunds stay PENDING until the Courier refund endpoint is deployed and
// activated, offsets are 0).

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Statement statuses (manual confirmation first, no automatic payout).
// disputed = the partner raises a dispute over the difference (GP-404); ops
// must review and resolve (/admin/statements/:id/resolve), and only after
// review passes is it set to confirmed; once confirmed it cannot be changed.
const (
	StatementStatusDraft     = "draft"
	StatementStatusDisputed  = "disputed"
	StatementStatusConfirmed = "confirmed"
)

// Paid statuses (counted in paid total and order count; including terminal PAID, reconcilable).
const statementPaidStatuses = "('PAID','DELIVERED','CLOSED')"

var ErrStatementNotFound = errors.New("vendor statement not found")

// VendorStatement statement snapshot (one per vendor+merchant+period; regeneration updates the draft).
type VendorStatement struct {
	Id            int64  `json:"id"`
	Vendor        string `json:"vendor"`
	PartnerId     int64  `json:"partner_id"`
	PeriodStart   string `json:"period_start"`
	PeriodEnd     string `json:"period_end"`
	PaidTotal     int64  `json:"paid_total"`
	DiscountTotal int64  `json:"discount_total"`
	RefundTotal   int64  `json:"refund_total"`
	SplitBase     int64  `json:"split_base"`
	SplitRateBp   int64  `json:"split_rate_bp"`
	SplitAmount   int64  `json:"split_amount"`
	Settlement    int64  `json:"settlement"`
	Diff          int64  `json:"diff"`
	OrderCount    int    `json:"order_count"`
	Status        string `json:"status"`
	ConfirmedBy   int64  `json:"confirmed_by"`
	ConfirmedAt   string `json:"confirmed_at"`
	// DisputeBy/DisputeAt/DisputeReason settlement difference dispute (GP-404):
	// recorded when the partner raises a dispute over the difference (non-empty
	// means an unresolved dispute exists); cleared after ops review and resolution.
	DisputeBy     int64  `json:"dispute_by"`
	DisputeAt     string `json:"dispute_at"`
	DisputeReason string `json:"dispute_reason"`
	CreatedBy     int64  `json:"created_by"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// StatementPaidAggregate paid aggregate (amount + order count).
type StatementPaidAggregate struct {
	Amount int64
	Count  int
}

// StatementLineItem statement line item (each paid order).
type StatementLineItem struct {
	OrderId     string
	GameId      string
	AccountId   string
	SkuId       string
	Status      string
	AmountCents int64
	PaidAt      string
}

// StatementDisputeRound dispute round trace (GP-404): one row per dispute,
// versioned timeline. The main table's dispute_reason keeps only the latest
// round overwritten; this table retains all dispute rounds and their reviewers,
// so difference responsibility can be traced per round ("when and why disputed,
// what the difference was then, who reviewed it").
type StatementDisputeRound struct {
	Id            int64  `json:"id"`
	StatementId   int64  `json:"statement_id"`
	RoundNo       int    `json:"round"`
	DisputeBy     int64  `json:"dispute_by"`
	DisputeAt     string `json:"dispute_at"`
	DisputeReason string `json:"dispute_reason"`
	DiffAtDispute int64  `json:"diff_at_dispute"`
	ResolvedBy    int64  `json:"resolved_by"`
	ResolvedAt    string `json:"resolved_at"`
	CreatedAt     string `json:"created_at"`
}

const disputeRoundColumns = "id, statement_id, round_no, dispute_by, dispute_at, dispute_reason, diff_at_dispute, resolved_by, resolved_at, created_at"

func scanStatementDisputeRound(r *StatementDisputeRound) []any {
	return []any{&r.Id, &r.StatementId, &r.RoundNo, &r.DisputeBy, &r.DisputeAt,
		&r.DisputeReason, &r.DiffAtDispute, &r.ResolvedBy, &r.ResolvedAt, &r.CreatedAt}
}

// StatementModel statement data access.
type StatementModel struct {
	db *sql.DB
}

func NewStatementModel(db *sql.DB) *StatementModel {
	return &StatementModel{db: db}
}

func (m *StatementModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS vendor_statements (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				vendor VARCHAR(64) NOT NULL,
				partner_id INTEGER NOT NULL,
				period_start VARCHAR(32) NOT NULL,
				period_end VARCHAR(32) NOT NULL,
				paid_total INTEGER NOT NULL DEFAULT 0,
				discount_total INTEGER NOT NULL DEFAULT 0,
				refund_total INTEGER NOT NULL DEFAULT 0,
				split_base INTEGER NOT NULL DEFAULT 0,
				split_rate_bp INTEGER NOT NULL DEFAULT 0,
				split_amount INTEGER NOT NULL DEFAULT 0,
				settlement INTEGER NOT NULL DEFAULT 0,
				diff INTEGER NOT NULL DEFAULT 0,
				order_count INTEGER NOT NULL DEFAULT 0,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				confirmed_by INTEGER NOT NULL DEFAULT 0,
				confirmed_at VARCHAR(32) NOT NULL DEFAULT '',
				dispute_by INTEGER NOT NULL DEFAULT 0,
				dispute_at VARCHAR(32) NOT NULL DEFAULT '',
				dispute_reason VARCHAR(256) NOT NULL DEFAULT '',
				created_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE (vendor, partner_id, period_start, period_end)
			)`,
			`CREATE TABLE IF NOT EXISTS vendor_statements (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				vendor VARCHAR(64) NOT NULL,
				partner_id BIGINT NOT NULL,
				period_start VARCHAR(32) NOT NULL,
				period_end VARCHAR(32) NOT NULL,
				paid_total BIGINT NOT NULL DEFAULT 0,
				discount_total BIGINT NOT NULL DEFAULT 0,
				refund_total BIGINT NOT NULL DEFAULT 0,
				split_base BIGINT NOT NULL DEFAULT 0,
				split_rate_bp BIGINT NOT NULL DEFAULT 0,
				split_amount BIGINT NOT NULL DEFAULT 0,
				settlement BIGINT NOT NULL DEFAULT 0,
				diff BIGINT NOT NULL DEFAULT 0,
				order_count BIGINT NOT NULL DEFAULT 0,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				confirmed_by BIGINT NOT NULL DEFAULT 0,
				confirmed_at VARCHAR(32) NOT NULL DEFAULT '',
				dispute_by BIGINT NOT NULL DEFAULT 0,
				dispute_at VARCHAR(32) NOT NULL DEFAULT '',
				dispute_reason VARCHAR(256) NOT NULL DEFAULT '',
				created_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_statement_key (vendor, partner_id, period_start, period_end),
				KEY idx_statement_partner (partner_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS statement_dispute_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				statement_id INTEGER NOT NULL,
				round_no INTEGER NOT NULL,
				dispute_by INTEGER NOT NULL,
				dispute_at VARCHAR(32) NOT NULL,
				dispute_reason VARCHAR(256) NOT NULL DEFAULT '',
				diff_at_dispute INTEGER NOT NULL DEFAULT 0,
				resolved_by INTEGER NOT NULL DEFAULT 0,
				resolved_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS statement_dispute_history (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				statement_id BIGINT NOT NULL,
				round_no INT NOT NULL,
				dispute_by BIGINT NOT NULL,
				dispute_at VARCHAR(32) NOT NULL,
				dispute_reason VARCHAR(256) NOT NULL DEFAULT '',
				diff_at_dispute BIGINT NOT NULL DEFAULT 0,
				resolved_by BIGINT NOT NULL DEFAULT 0,
				resolved_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				KEY idx_statement_dispute_history (statement_id, round_no)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create statement tables (tried both SQLite and MySQL forms)")
			}
		}
	}
	// Add dispute columns to existing databases (GP-404 settlement difference
	// handling): CREATE TABLE IF NOT EXISTS does not add columns to existing
	// tables, so try ALTER once per dialect (existing column counts as success,
	// does not block startup).
	return m.migrateStatementColumns()
}

// migrateStatementColumns adds the dispute_by/dispute_at/dispute_reason
// columns to existing vendor_statements (same convention as
// couponmodel.migrateCouponColumns).
func (m *StatementModel) migrateStatementColumns() error {
	lastErr := error(nil)
	for _, stmt := range []string{
		`ALTER TABLE vendor_statements ADD COLUMN dispute_by BIGINT NOT NULL DEFAULT 0`,
		`ALTER TABLE vendor_statements ADD COLUMN dispute_at VARCHAR(32) NOT NULL DEFAULT ''`,
		`ALTER TABLE vendor_statements ADD COLUMN dispute_reason VARCHAR(256) NOT NULL DEFAULT ''`,
	} {
		if _, err := m.db.Exec(stmt); err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		return nil
	}
	msg := lastErr.Error()
	if strings.Contains(msg, "duplicate column") || strings.Contains(msg, "exists") ||
		strings.Contains(msg, "already exists") || strings.Contains(msg, "duplicate") {
		return nil // columns already added
	}
	return lastErr
}

const statementColumns = "id, vendor, partner_id, period_start, period_end, paid_total, discount_total, refund_total, split_base, split_rate_bp, split_amount, settlement, diff, order_count, status, confirmed_by, confirmed_at, dispute_by, dispute_at, dispute_reason, created_by, created_at, updated_at"

func scanStatement(s *VendorStatement) []any {
	return []any{&s.Id, &s.Vendor, &s.PartnerId, &s.PeriodStart, &s.PeriodEnd,
		&s.PaidTotal, &s.DiscountTotal, &s.RefundTotal, &s.SplitBase, &s.SplitRateBp,
		&s.SplitAmount, &s.Settlement, &s.Diff, &s.OrderCount, &s.Status,
		&s.ConfirmedBy, &s.ConfirmedAt, &s.DisputeBy, &s.DisputeAt, &s.DisputeReason,
		&s.CreatedBy, &s.CreatedAt, &s.UpdatedAt}
}

// UpsertStatement stores the statement snapshot (same key updates the draft; confirmed ones rejected by the logic layer).
func (m *StatementModel) UpsertStatement(s *VendorStatement) error {
	now := nowUTC()
	if s.CreatedAt == "" {
		s.CreatedAt = now
	}
	s.UpdatedAt = now
	_, err := m.db.Exec(
		`INSERT INTO vendor_statements (vendor, partner_id, period_start, period_end, paid_total, discount_total, refund_total, split_base, split_rate_bp, split_amount, settlement, diff, order_count, status, confirmed_by, confirmed_at, dispute_by, dispute_at, dispute_reason, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(vendor, partner_id, period_start, period_end) DO UPDATE SET
		   paid_total = excluded.paid_total, discount_total = excluded.discount_total,
		   refund_total = excluded.refund_total, split_base = excluded.split_base,
		   split_rate_bp = excluded.split_rate_bp, split_amount = excluded.split_amount,
		   settlement = excluded.settlement, diff = excluded.diff,
		   order_count = excluded.order_count, updated_at = excluded.updated_at`,
		s.Vendor, s.PartnerId, s.PeriodStart, s.PeriodEnd, s.PaidTotal, s.DiscountTotal,
		s.RefundTotal, s.SplitBase, s.SplitRateBp, s.SplitAmount, s.Settlement, s.Diff,
		s.OrderCount, s.Status, s.ConfirmedBy, s.ConfirmedAt, s.DisputeBy, s.DisputeAt, s.DisputeReason,
		s.CreatedBy, s.CreatedAt, s.UpdatedAt,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			_, err2 := m.db.Exec(
				`INSERT INTO vendor_statements (vendor, partner_id, period_start, period_end, paid_total, discount_total, refund_total, split_base, split_rate_bp, split_amount, settlement, diff, order_count, status, confirmed_by, confirmed_at, dispute_by, dispute_at, dispute_reason, created_by, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON DUPLICATE KEY UPDATE
				   paid_total = VALUES(paid_total), discount_total = VALUES(discount_total),
				   refund_total = VALUES(refund_total), split_base = VALUES(split_base),
				   split_rate_bp = VALUES(split_rate_bp), split_amount = VALUES(split_amount),
				   settlement = VALUES(settlement), diff = VALUES(diff),
				   order_count = VALUES(order_count), updated_at = VALUES(updated_at)`,
				s.Vendor, s.PartnerId, s.PeriodStart, s.PeriodEnd, s.PaidTotal, s.DiscountTotal,
				s.RefundTotal, s.SplitBase, s.SplitRateBp, s.SplitAmount, s.Settlement, s.Diff,
				s.OrderCount, s.Status, s.ConfirmedBy, s.ConfirmedAt, s.DisputeBy, s.DisputeAt, s.DisputeReason,
				s.CreatedBy, s.CreatedAt, s.UpdatedAt,
			)
			return err2
		}
		return err
	}
	return nil
}

func (m *StatementModel) Get(id int64) (*VendorStatement, error) {
	var s VendorStatement
	err := m.db.QueryRow(`SELECT `+statementColumns+` FROM vendor_statements WHERE id = ?`, id).Scan(scanStatement(&s)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrStatementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GetByKey fetches by vendor+merchant+period (regeneration detection; returns ErrStatementNotFound if absent).
func (m *StatementModel) GetByKey(vendor string, partnerID int64, start, end string) (*VendorStatement, error) {
	var s VendorStatement
	err := m.db.QueryRow(
		`SELECT `+statementColumns+` FROM vendor_statements WHERE vendor = ? AND partner_id = ? AND period_start = ? AND period_end = ?`,
		vendor, partnerID, start, end,
	).Scan(scanStatement(&s)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrStatementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GetForPartner fetches by document id + partner ownership (GP-404 partner
// self-service surface: row-level isolation; documents not owned by the caller
// are treated as nonexistent to avoid cross-partner enumeration).
func (m *StatementModel) GetForPartner(id, partnerID int64) (*VendorStatement, error) {
	var s VendorStatement
	err := m.db.QueryRow(`SELECT `+statementColumns+` FROM vendor_statements WHERE id = ? AND partner_id = ?`,
		id, partnerID).Scan(scanStatement(&s)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrStatementNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ListStatements statement list (filterable by vendor/partner/status, bounded).
func (m *StatementModel) ListStatements(vendor string, partnerID int64, status string, limit, offset int) ([]*VendorStatement, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + statementColumns + ` FROM vendor_statements WHERE 1=1`
	args := []any{}
	if vendor != "" {
		q += ` AND vendor = ?`
		args = append(args, vendor)
	}
	if partnerID > 0 {
		q += ` AND partner_id = ?`
		args = append(args, partnerID)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d OFFSET %d`, limit, offset)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*VendorStatement, 0, limit)
	for rows.Next() {
		var s VendorStatement
		if err := rows.Scan(scanStatement(&s)...); err != nil {
			return nil, err
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

// UpdateSettlement manually enters the channel settlement amount and recomputes the difference (rejected by the logic layer after confirmation).
func (m *StatementModel) UpdateSettlement(id, settlement, diff int64) error {
	_, err := m.db.Exec(
		`UPDATE vendor_statements SET settlement = ?, diff = ?, updated_at = ? WHERE id = ?`,
		settlement, diff, nowUTC(), id,
	)
	return err
}

// ConfirmStatement manual confirmation (no automatic payout; after confirmation
// the settlement amount cannot be changed nor the statement regenerated).
// Confirmation also clears the dispute flags (ops review completed).
func (m *StatementModel) ConfirmStatement(id, by int64) error {
	_, err := m.db.Exec(
		`UPDATE vendor_statements SET status = 'confirmed', confirmed_by = ?, confirmed_at = ?,
		   dispute_by = 0, dispute_at = '', dispute_reason = '', updated_at = ? WHERE id = ?`,
		by, nowUTC(), nowUTC(), id,
	)
	return err
}

// DisputeStatement partner raises a dispute over the difference (GP-404
// settlement difference handling): status becomes disputed and records the
// disputer and reason; confirmed documents cannot be disputed (rejected by the logic layer).
func (m *StatementModel) DisputeStatement(id, by int64, reason string) error {
	_, err := m.db.Exec(
		`UPDATE vendor_statements SET status = 'disputed', dispute_by = ?, dispute_at = ?,
		   dispute_reason = ?, updated_at = ? WHERE id = ?`,
		by, nowUTC(), reason, nowUTC(), id,
	)
	return err
}

// ClearDispute ops reviews and resolves the dispute (GP-404): clears the
// dispute flags and returns to draft; ops then updates the settlement amount and confirms.
func (m *StatementModel) ClearDispute(id int64) error {
	_, err := m.db.Exec(
		`UPDATE vendor_statements SET status = 'draft', dispute_by = 0, dispute_at = '',
		   dispute_reason = '', updated_at = ? WHERE id = ?`,
		nowUTC(), id,
	)
	return err
}

// RecordDisputeRound records one dispute round (GP-404 versioned trace):
// round = the document's existing max round + 1, storing the disputer, reason
// and difference snapshot at the time. Returns this round's number.
func (m *StatementModel) RecordDisputeRound(statementID, by int64, reason string, diff int64) (int, error) {
	now := nowUTC()
	var last int
	err := m.db.QueryRow(
		`SELECT COALESCE(MAX(round_no), 0) FROM statement_dispute_history WHERE statement_id = ?`,
		statementID).Scan(&last)
	if err != nil {
		return 0, err
	}
	round := last + 1
	_, err = m.db.Exec(
		`INSERT INTO statement_dispute_history (statement_id, round_no, dispute_by, dispute_at, dispute_reason, diff_at_dispute, resolved_by, resolved_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, 0, '', ?)`,
		statementID, round, by, now, reason, diff, now,
	)
	if err != nil {
		return 0, err
	}
	return round, nil
}

// ResolveLatestDisputeRound closes the latest unresolved dispute round after
// ops review: fills the reviewer and review time. Returns whether it matched
// (no unresolved round = false, no error).
func (m *StatementModel) ResolveLatestDisputeRound(statementID, by int64) (bool, error) {
	now := nowUTC()
	var round int
	err := m.db.QueryRow(
		`SELECT COALESCE(MAX(round_no), 0) FROM statement_dispute_history WHERE statement_id = ? AND resolved_at = ''`,
		statementID).Scan(&round)
	if err != nil {
		return false, err
	}
	if round <= 0 {
		return false, nil
	}
	res, err := m.db.Exec(
		`UPDATE statement_dispute_history SET resolved_by = ?, resolved_at = ? WHERE statement_id = ? AND round_no = ? AND resolved_at = ''`,
		by, now, statementID, round,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListDisputeRounds dispute round timeline (admin surface): ascending by round, including unresolved rounds.
func (m *StatementModel) ListDisputeRounds(statementID int64) ([]*StatementDisputeRound, error) {
	rows, err := m.db.Query(
		`SELECT `+disputeRoundColumns+` FROM statement_dispute_history WHERE statement_id = ? ORDER BY round_no ASC`,
		statementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*StatementDisputeRound, 0, 8)
	for rows.Next() {
		var r StatementDisputeRound
		if err := rows.Scan(scanStatementDisputeRound(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ListDifferences settlement difference list (GP-404): statements under the
// partner with diff ≠ 0, sorted by absolute difference descending (handle
// periods with larger deviation first). vendor filter left empty means all vendors.
func (m *StatementModel) ListDifferences(partnerID int64, vendor string, limit int) ([]*VendorStatement, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + statementColumns + ` FROM vendor_statements
		 WHERE partner_id = ? AND diff <> 0`
	args := []any{partnerID}
	if vendor != "" {
		q += ` AND vendor = ?`
		args = append(args, vendor)
	}
	// ABS() is consistent across both dialects; periods with zero difference do not enter the list.
	q += fmt.Sprintf(` ORDER BY ABS(diff) DESC, id DESC LIMIT %d`, limit)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*VendorStatement, 0, limit)
	for rows.Next() {
		var s VendorStatement
		if err := rows.Scan(scanStatement(&s)...); err != nil {
			return nil, err
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

// StatementPaidAggregate paid aggregate within the period (paid order amount and count).
func (m *StatementModel) StatementPaidAggregate(partnerID int64, start, end string) (*StatementPaidAggregate, error) {
	var a StatementPaidAggregate
	err := m.db.QueryRow(
		`SELECT COALESCE(SUM(amount_cents), 0), COUNT(*) FROM order_projection
		 WHERE partner_id = ? AND status IN `+statementPaidStatuses+` AND paid_at >= ? AND paid_at <= ?`,
		partnerID, start, end,
	).Scan(&a.Amount, &a.Count)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// StatementDiscountAggregate discount borne within the period (GP-305 coupon
// concession: coupon_order_links ⋈ order_projection, counting only paid
// orders, attributed to the period by paid_at).
func (m *StatementModel) StatementDiscountAggregate(partnerID int64, start, end string) (int64, error) {
	var total int64
	err := m.db.QueryRow(
		`SELECT COALESCE(SUM(l.discount_cents), 0) FROM coupon_order_links l
		 JOIN order_projection p ON p.order_id = l.order_id
		 WHERE p.partner_id = ? AND p.status IN `+statementPaidStatuses+` AND p.paid_at >= ? AND p.paid_at <= ?`,
		partnerID, start, end,
	).Scan(&total)
	if err != nil {
		return 0, err
	}
	return total, nil
}

// StatementRefundAggregate executed refund offsets within the period
// (EXECUTED; 0 before the executor is wired in).
func (m *StatementModel) StatementRefundAggregate(partnerID int64, start, end string) (int64, error) {
	var total int64
	err := m.db.QueryRow(
		`SELECT COALESCE(SUM(r.amount_cents), 0) FROM refund_requests r
		 JOIN order_projection p ON p.order_id = r.order_id
		 WHERE p.partner_id = ? AND r.status = 'EXECUTED' AND r.created_at >= ? AND r.created_at <= ?`,
		partnerID, start, end,
	).Scan(&total)
	return total, err
}

// StatementLineItems statement line items (each paid order, ascending by paid time).
func (m *StatementModel) StatementLineItems(partnerID int64, start, end string) ([]*StatementLineItem, error) {
	rows, err := m.db.Query(
		`SELECT order_id, game_id, account_id, sku_id, status, amount_cents, paid_at
		 FROM order_projection
		 WHERE partner_id = ? AND status IN `+statementPaidStatuses+` AND paid_at >= ? AND paid_at <= ?
		 ORDER BY paid_at ASC`,
		partnerID, start, end,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*StatementLineItem, 0)
	for rows.Next() {
		var it StatementLineItem
		if err := rows.Scan(&it.OrderId, &it.GameId, &it.AccountId, &it.SkuId, &it.Status, &it.AmountCents, &it.PaidAt); err != nil {
			return nil, err
		}
		out = append(out, &it)
	}
	return out, rows.Err()
}
