package model

// GP-305 coupon domain: definition (coupons, server-side configuration;
// client amounts are not trusted), claiming (user_coupons, request_id
// idempotency + per_user_limit), and redemption links (coupon_order_links,
// the order↔coupon discount-bearing ledger).
//
// Quote semantics (compatible with the Courier skuId order contract): order
// placement submits only sku_id + coupon_ids; amounts are always computed
// server-side — threshold (list ≥ threshold_cents), discount (fixed direct
// deduction / percent_bp floored by basis points, capped so it does not
// exceed list), stacking (only stackable coupons combine; non-stackable
// ones are single). The Courier Frozen v1.1 order API is read-only on
// {skuId}, so the discounted price cannot be passed down to Courier; the
// discount is therefore recorded in our own "discount-bearing" ledger
// (coupon_order_links.discount_cents) to offset the GP-205 revenue-share
// base (split_base = paid − discount − refunds) — what Courier actually
// collects is still the list price; see todo (realizing the discount at
// collection requires Courier promotion support, and Frozen is read-only
// so it cannot change).
//
// State machine: claimed (claimed) → locked (order placement hold) →
// used (redeemed on PAID) → claimed (returned on refund EXECUTED; the coupon
// is reusable and validity still follows coupon.end_at).

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrCouponNotFound      = errors.New("coupon not found")
	ErrUserCouponNotFound  = errors.New("user coupon not found")
	ErrCouponStateConflict = errors.New("coupon state conflict")
)

// Coupon statuses / discount types.
const (
	CouponStatusDraft     = "draft"
	CouponStatusPublished = "published"
	CouponStatusDisabled  = "disabled"

	CouponDiscountFixed     = "fixed"      // direct deduction (discount_value in cents)
	CouponDiscountPercentBp = "percent_bp" // by basis points (discount_value = bp, 10000 = 100%)

	UserCouponStatusClaimed = "claimed"
	UserCouponStatusLocked  = "locked"
	UserCouponStatusUsed    = "used"
	UserCouponStatusExpired = "expired"
)

// Coupon is the coupon definition (server-side configuration domain).
type Coupon struct {
	Id             int64  `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	GameId         string `json:"game_id"`
	SkuId          string `json:"sku_id"` // empty = all skus
	ThresholdCents int64  `json:"threshold_cents"`
	DiscountType   string `json:"discount_type"`
	DiscountValue  int64  `json:"discount_value"`
	Stackable      bool   `json:"stackable"`
	PerUserLimit   int64  `json:"per_user_limit"`
	TotalCount     int64  `json:"total_count"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
	Status         string `json:"status"`
	CreatedBy      int64  `json:"created_by"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// UserCoupon is a claimed coupon (per account).
type UserCoupon struct {
	Id            int64  `json:"id"`
	CouponId      int64  `json:"coupon_id"`
	UserId        int64  `json:"user_id"`
	RequestId     string `json:"request_id"`
	Status        string `json:"status"`
	ClaimedAt     string `json:"claimed_at"`
	LockedOrderId string `json:"locked_order_id"`
	UsedOrderId   string `json:"used_order_id"`
	UsedAt        string `json:"used_at"`
}

// CouponOrderLink is the order↔coupon redemption link (discount-bearing ledger).
type CouponOrderLink struct {
	Id            int64  `json:"id"`
	OrderId       string `json:"order_id"`
	CouponId      int64  `json:"coupon_id"`
	UserCouponId  int64  `json:"user_coupon_id"`
	DiscountCents int64  `json:"discount_cents"`
	Snapshot      string `json:"snapshot"`
	CreatedAt     string `json:"created_at"`
}

// CouponModel is the coupon domain data access (three tables share one db).
type CouponModel struct {
	db *sql.DB
}

func NewCouponModel(db *sql.DB) *CouponModel {
	return &CouponModel{db: db}
}

func (m *CouponModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS coupons (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				code VARCHAR(64) NOT NULL UNIQUE,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				sku_id VARCHAR(64) NOT NULL DEFAULT '',
				threshold_cents INTEGER NOT NULL DEFAULT 0,
				discount_type VARCHAR(16) NOT NULL,
				discount_value INTEGER NOT NULL DEFAULT 0,
				stackable INTEGER NOT NULL DEFAULT 0,
				per_user_limit INTEGER NOT NULL DEFAULT 1,
				total_count INTEGER NOT NULL DEFAULT 0,
				start_at VARCHAR(32) NOT NULL,
				end_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				created_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS coupons (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				code VARCHAR(64) NOT NULL,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				sku_id VARCHAR(64) NOT NULL DEFAULT '',
				threshold_cents BIGINT NOT NULL DEFAULT 0,
				discount_type VARCHAR(16) NOT NULL,
				discount_value BIGINT NOT NULL DEFAULT 0,
				stackable TINYINT(1) NOT NULL DEFAULT 0,
				per_user_limit BIGINT NOT NULL DEFAULT 1,
				total_count BIGINT NOT NULL DEFAULT 0,
				start_at VARCHAR(32) NOT NULL,
				end_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				created_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_coupons_code (code),
				KEY idx_coupons_game_status (game_id, status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS user_coupons (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				coupon_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				request_id VARCHAR(128) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'claimed',
				claimed_at VARCHAR(32) NOT NULL,
				locked_order_id VARCHAR(128) NOT NULL DEFAULT '',
				locked_at VARCHAR(32) NOT NULL DEFAULT '',
				used_order_id VARCHAR(128) NOT NULL DEFAULT '',
				used_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE (coupon_id, user_id, request_id)
			)`,
			`CREATE TABLE IF NOT EXISTS user_coupons (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				coupon_id BIGINT NOT NULL,
				user_id BIGINT NOT NULL,
				request_id VARCHAR(128) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'claimed',
				claimed_at VARCHAR(32) NOT NULL,
				locked_order_id VARCHAR(128) NOT NULL DEFAULT '',
				locked_at VARCHAR(32) NOT NULL DEFAULT '',
				used_order_id VARCHAR(128) NOT NULL DEFAULT '',
				used_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE KEY uk_user_coupon_request (coupon_id, user_id, request_id),
				KEY idx_user_coupons_user (user_id, status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS coupon_order_links (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				order_id VARCHAR(128) NOT NULL,
				coupon_id INTEGER NOT NULL,
				user_coupon_id INTEGER NOT NULL,
				discount_cents INTEGER NOT NULL DEFAULT 0,
				snapshot TEXT NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (order_id, user_coupon_id)
			)`,
			`CREATE TABLE IF NOT EXISTS coupon_order_links (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				order_id VARCHAR(128) NOT NULL,
				coupon_id BIGINT NOT NULL,
				user_coupon_id BIGINT NOT NULL,
				discount_cents BIGINT NOT NULL DEFAULT 0,
				snapshot TEXT NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_link_order_user (order_id, user_coupon_id),
				KEY idx_links_order (order_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create coupon tables (tried both SQLite and MySQL forms)")
			}
		}
	}
	// locked_at (P0 fix): lock timestamp; the timeout release scan (releasing
	// coupons that are locked and long unpaid after order placement back to
	// claimed) relies on it to judge expiry. Backfills the column on existing
	// databases (both dialects; skipped when it already exists), and old rows
	// keep '' and do not participate in release.
	return m.migrateCouponColumns()
}

// migrateCouponColumns backfills the column on existing databases (SQLite/MySQL
// both dialects; an already-existing column counts as success, same policy as
// community migratePostColumns).
func (m *CouponModel) migrateCouponColumns() error {
	alterSQLite := `ALTER TABLE user_coupons ADD COLUMN locked_at VARCHAR(32) NOT NULL DEFAULT ''`
	alterMySQL := `ALTER TABLE user_coupons ADD COLUMN locked_at VARCHAR(32) NOT NULL DEFAULT ''`
	lastErr := error(nil)
	for _, stmt := range []string{alterSQLite, alterMySQL} {
		if _, err := m.db.Exec(stmt); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	msg := lastErr.Error()
	if strings.Contains(msg, "duplicate column") || strings.Contains(msg, "exists") {
		return nil // column already backfilled
	}
	return lastErr
}

const couponColumns = "id, code, name, game_id, sku_id, threshold_cents, discount_type, discount_value, stackable, per_user_limit, total_count, start_at, end_at, status, created_by, created_at, updated_at"

func scanCoupon(c *Coupon) []any {
	return []any{&c.Id, &c.Code, &c.Name, &c.GameId, &c.SkuId, &c.ThresholdCents,
		&c.DiscountType, &c.DiscountValue, &c.Stackable, &c.PerUserLimit, &c.TotalCount,
		&c.StartAt, &c.EndAt, &c.Status, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt}
}

const userCouponColumns = "id, coupon_id, user_id, request_id, status, claimed_at, locked_order_id, used_order_id, used_at"

func scanUserCoupon(u *UserCoupon) []any {
	return []any{&u.Id, &u.CouponId, &u.UserId, &u.RequestId, &u.Status, &u.ClaimedAt,
		&u.LockedOrderId, &u.UsedOrderId, &u.UsedAt}
}

const couponLinkColumns = "id, order_id, coupon_id, user_coupon_id, discount_cents, snapshot, created_at"

func scanCouponLink(l *CouponOrderLink) []any {
	return []any{&l.Id, &l.OrderId, &l.CouponId, &l.UserCouponId, &l.DiscountCents,
		&l.Snapshot, &l.CreatedAt}
}

func (m *CouponModel) CreateCoupon(c *Coupon) error {
	now := nowUTC()
	c.CreatedAt, c.UpdatedAt = now, now
	res, err := m.db.Exec(
		`INSERT INTO coupons (code, name, game_id, sku_id, threshold_cents, discount_type, discount_value, stackable, per_user_limit, total_count, start_at, end_at, status, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Code, c.Name, c.GameId, c.SkuId, c.ThresholdCents, c.DiscountType, c.DiscountValue,
		c.Stackable, c.PerUserLimit, c.TotalCount, c.StartAt, c.EndAt, c.Status, c.CreatedBy, now, now)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id > 0 {
		c.Id = id
	}
	return nil
}

func (m *CouponModel) UpdateCoupon(c *Coupon) error {
	_, err := m.db.Exec(
		`UPDATE coupons SET code=?, name=?, game_id=?, sku_id=?, threshold_cents=?, discount_type=?, discount_value=?, stackable=?, per_user_limit=?, total_count=?, start_at=?, end_at=?, updated_at=? WHERE id=?`,
		c.Code, c.Name, c.GameId, c.SkuId, c.ThresholdCents, c.DiscountType, c.DiscountValue,
		c.Stackable, c.PerUserLimit, c.TotalCount, c.StartAt, c.EndAt, nowUTC(), c.Id)
	return err
}

func (m *CouponModel) SetCouponStatus(id int64, status string) error {
	_, err := m.db.Exec(`UPDATE coupons SET status=?, updated_at=? WHERE id=?`, status, nowUTC(), id)
	return err
}

func (m *CouponModel) GetCoupon(id int64) (*Coupon, error) {
	var c Coupon
	err := m.db.QueryRow(`SELECT `+couponColumns+` FROM coupons WHERE id=?`, id).
		Scan(scanCoupon(&c)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCouponNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (m *CouponModel) GetCouponByCode(code string) (*Coupon, error) {
	var c Coupon
	err := m.db.QueryRow(`SELECT `+couponColumns+` FROM coupons WHERE code=?`, code).
		Scan(scanCoupon(&c)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCouponNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListCoupons lists for the admin surface (filterable by game_id/status, bounded).
func (m *CouponModel) ListCoupons(gameID, status string, limit int) ([]*Coupon, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where, args := []string{"1=1"}, []any{}
	if gameID != "" {
		where = append(where, "game_id = ?")
		args = append(args, gameID)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	rows, err := m.db.Query(`SELECT `+couponColumns+` FROM coupons WHERE `+
		strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Coupon
	for rows.Next() {
		var c Coupon
		if err := rows.Scan(scanCoupon(&c)...); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// ClaimCoupon claims a coupon (idempotent: the same (coupon_id,user_id,
// request_id) returns the existing row). created=true means this call
// actually inserted a new row (for the caller's claim-limit counting);
// false is an idempotent replay returning the existing row.
func (m *CouponModel) ClaimCoupon(c *UserCoupon) (*UserCoupon, bool, error) {
	c.ClaimedAt = nowUTC()
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO user_coupons (coupon_id, user_id, request_id, status, claimed_at)
		 VALUES (?, ?, ?, ?, ?)`,
		c.CouponId, c.UserId, c.RequestId, UserCouponStatusClaimed, c.ClaimedAt)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			res, err = m.db.Exec(
				`INSERT IGNORE INTO user_coupons (coupon_id, user_id, request_id, status, claimed_at)
				 VALUES (?, ?, ?, ?, ?)`,
				c.CouponId, c.UserId, c.RequestId, UserCouponStatusClaimed, c.ClaimedAt)
		}
		if err != nil {
			return nil, false, err
		}
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if id, err := res.LastInsertId(); err == nil && id > 0 {
			c.Id = id
		}
		c.Status = UserCouponStatusClaimed
		return c, true, nil
	}
	existing, err := m.GetUserCouponByRequest(c.CouponId, c.UserId, c.RequestId)
	return existing, false, err
}

func (m *CouponModel) GetUserCoupon(id int64) (*UserCoupon, error) {
	var u UserCoupon
	err := m.db.QueryRow(`SELECT `+userCouponColumns+` FROM user_coupons WHERE id=?`, id).
		Scan(scanUserCoupon(&u)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserCouponNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetClaimedUserCoupon fetches any claimed instance of this coupon for the
// user when locking one for order placement (instances are equivalent when the
// claim limit > 1, so any one works); the query converges on user_id, so
// instances held by others are not visible.
func (m *CouponModel) GetClaimedUserCoupon(couponID, userID int64) (*UserCoupon, error) {
	var u UserCoupon
	err := m.db.QueryRow(
		`SELECT `+userCouponColumns+` FROM user_coupons WHERE coupon_id=? AND user_id=? AND status=? ORDER BY id LIMIT 1`,
		couponID, userID, UserCouponStatusClaimed).Scan(scanUserCoupon(&u)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserCouponNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (m *CouponModel) GetUserCouponByRequest(couponID, userID int64, requestID string) (*UserCoupon, error) {
	var u UserCoupon
	err := m.db.QueryRow(
		`SELECT `+userCouponColumns+` FROM user_coupons WHERE coupon_id=? AND user_id=? AND request_id=?`,
		couponID, userID, requestID).Scan(scanUserCoupon(&u)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserCouponNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// CountUserCouponClaims counts instances in all statuses (claim/redemption
// occupancy check: instances exist but none is lockable (claimed) → 409 "already
// occupied or used"; zero instances → 400 "not claimed").
func (m *CouponModel) CountUserCouponClaims(couponID, userID int64) (int64, error) {
	var n int64
	err := m.db.QueryRow(`SELECT COUNT(*) FROM user_coupons WHERE coupon_id=? AND user_id=?`, couponID, userID).Scan(&n)
	return n, err
}

// CountUserCouponClaimed counts only claimed (claimed but not locked)
// instances. The claim limit is enforced on this count (P0 fix): locked is
// the transient state of an order placement hold and does not count against
// the quota; after a timeout release returns it to claimed it is still
// constrained — locking a coupon adds no new holdings, so locked is always
// ≤ claimed and the quota cannot be bypassed by the order action; counting
// locked would let "lock without paying" occupancy slip through.
func (m *CouponModel) CountUserCouponClaimed(couponID, userID int64) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM user_coupons WHERE coupon_id=? AND user_id=? AND status=?`,
		couponID, userID, UserCouponStatusClaimed).Scan(&n)
	return n, err
}

func (m *CouponModel) CountCouponUsed(couponID int64) (int64, error) {
	var n int64
	err := m.db.QueryRow(`SELECT COUNT(*) FROM user_coupons WHERE coupon_id=? AND status=?`, couponID, UserCouponStatusUsed).Scan(&n)
	return n, err
}

// LockUserCoupon places the order-placement hold: claimed → locked
// (concurrency safe: conditional UPDATE; locked_at is written for the timeout
// release scan to judge expiry).
func (m *CouponModel) LockUserCoupon(userCouponID int64, orderID string) error {
	res, err := m.db.Exec(
		`UPDATE user_coupons SET status=?, locked_order_id=?, locked_at=?, used_at='' WHERE id=? AND status=?`,
		UserCouponStatusLocked, orderID, nowUTC(), userCouponID, UserCouponStatusClaimed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrCouponStateConflict
	}
	return nil
}

// ReleaseExpiredLocked releases on timeout (P0 fix): locked coupons whose
// locked_at is earlier than olderThan are released back to claimed
// (locked_order_id/locked_at cleared, idempotent conditional UPDATE). Whether
// the order is already paid is decided by the caller: paid (PAID) orders are
// never hit by this method — release only targets orphan locks left unpaid for
// a long time. Returns the number of released coupons and their order IDs (for
// audit), so release logs can be reconciled.
func (m *CouponModel) ReleaseExpiredLocked(olderThan string) (int, []string, error) {
	rows, err := m.db.Query(
		`SELECT id, locked_order_id FROM user_coupons WHERE status=? AND locked_at != '' AND locked_at < ?`,
		UserCouponStatusLocked, olderThan)
	if err != nil {
		return 0, nil, err
	}
	type rel struct {
		id      int64
		orderID string
	}
	var targets []rel
	for rows.Next() {
		var r rel
		if err := rows.Scan(&r.id, &r.orderID); err != nil {
			_ = rows.Close()
			return 0, nil, err
		}
		targets = append(targets, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, nil, err
	}
	_ = rows.Close()
	released := 0
	var orderIDs []string
	for _, r := range targets {
		res, err := m.db.Exec(
			`UPDATE user_coupons SET status=?, locked_order_id='', locked_at='' WHERE id=? AND status=? AND locked_at < ?`,
			UserCouponStatusClaimed, r.id, UserCouponStatusLocked, olderThan)
		if err != nil {
			return released, orderIDs, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			released++
			orderIDs = append(orderIDs, r.orderID)
		}
	}
	return released, orderIDs, nil
}

// UnlockUserCoupon rolls back a failed order placement: locked → claimed.
func (m *CouponModel) UnlockUserCoupon(userCouponID int64) error {
	_, err := m.db.Exec(
		`UPDATE user_coupons SET status=?, locked_order_id='' WHERE id=? AND status=?`,
		UserCouponStatusClaimed, userCouponID, UserCouponStatusLocked)
	return err
}

// MarkCouponUsedByOrder redeems on PAID: locked → used (order ownership verified).
func (m *CouponModel) MarkCouponUsedByOrder(orderID string) error {
	_, err := m.db.Exec(
		`UPDATE user_coupons SET status=?, used_order_id=locked_order_id, used_at=? WHERE status=? AND locked_order_id=?`,
		UserCouponStatusUsed, nowUTC(), UserCouponStatusLocked, orderID)
	return err
}

// ReturnCouponsByOrder returns coupons on refund: used/locked → claimed (reusable).
func (m *CouponModel) ReturnCouponsByOrder(orderID string) error {
	_, err := m.db.Exec(
		`UPDATE user_coupons SET status=?, locked_order_id='', used_order_id='', used_at='' WHERE (status=? OR status=?) AND (locked_order_id=? OR used_order_id=?)`,
		UserCouponStatusClaimed, UserCouponStatusUsed, UserCouponStatusLocked, orderID, orderID)
	return err
}

func (m *CouponModel) LinkOrderCoupon(l *CouponOrderLink) error {
	l.CreatedAt = nowUTC()
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO coupon_order_links (order_id, coupon_id, user_coupon_id, discount_cents, snapshot, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		l.OrderId, l.CouponId, l.UserCouponId, l.DiscountCents, l.Snapshot, l.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			_, err = m.db.Exec(
				`INSERT IGNORE INTO coupon_order_links (order_id, coupon_id, user_coupon_id, discount_cents, snapshot, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				l.OrderId, l.CouponId, l.UserCouponId, l.DiscountCents, l.Snapshot, l.CreatedAt)
		}
		return err
	}
	return nil
}

func (m *CouponModel) ListLinksByOrder(orderID string) ([]*CouponOrderLink, error) {
	rows, err := m.db.Query(`SELECT `+couponLinkColumns+` FROM coupon_order_links WHERE order_id=? ORDER BY id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*CouponOrderLink
	for rows.Next() {
		var l CouponOrderLink
		if err := rows.Scan(scanCouponLink(&l)...); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// ListUserCoupons lists a user's coupons (filterable by status, bounded at 100).
func (m *CouponModel) ListUserCoupons(userID int64, status string, limit int) ([]*UserCoupon, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where, args := []string{"user_id = ?"}, []any{userID}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	rows, err := m.db.Query(`SELECT `+userCouponColumns+` FROM user_coupons WHERE `+
		strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserCoupon
	for rows.Next() {
		var u UserCoupon
		if err := rows.Scan(scanUserCoupon(&u)...); err != nil {
			return nil, err
		}
		out = append(out, &u)
	}
	return out, rows.Err()
}
