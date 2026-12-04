package model

// GP-302 reward grant ledger: unique by (order_id, activity_id) — repeated
// evaluations/repeated events do not grant twice (idempotent granting). Each
// row keeps an order and reward snapshot (matched activity version, multiplier
// semantics, base/extra/total quantities, target and amount paid), so later
// activity edits do not change old ledger rows; records survive queries after
// the activity is retired. Bonus currency is not cash revenue and is not part
// of the revenue-share base.

import (
	"database/sql"
	"errors"
	"strings"
)

const (
	RewardStatusGranted = "granted"
	RewardStatusRevoked = "revoked" // GP-303 revoked after a refund drops cumulative recharge below the milestone

	// Rule types (GP-302 multiplier / GP-303 first_purchase, cumulative_recharge)
	RuleTypeMultiplier    = "multiplier"
	RuleTypeFirstPurchase = "first_purchase"
	RuleTypeCumulative    = "cumulative_recharge"
)

// ErrRewardGrantNotFound means the ledger row does not exist.
var ErrRewardGrantNotFound = errors.New("reward grant not found")

// RewardGrant is a reward grant ledger row.
type RewardGrant struct {
	Id              int64  `json:"id"`
	OrderId         string `json:"order_id"`
	ActivityId      int64  `json:"activity_id"`
	ActivityVersion int64  `json:"activity_version"`
	GameId          string `json:"game_id"`
	ServerId        int64  `json:"server_id"`
	RoleId          string `json:"role_id"`
	AccountId       string `json:"account_id"`
	SkuId           string `json:"sku_id"`
	PaidCents       int64  `json:"paid_cents"`
	Currency        string `json:"currency"`
	BaseQuantity    int64  `json:"base_quantity"`
	ExtraQuantity   int64  `json:"extra_quantity"`
	TotalQuantity   int64  `json:"total_quantity"`
	RateMode        string `json:"rate_mode"` // total | extra (multiplier only)
	RateBp          int64  `json:"rate_bp"`
	// RuleType is the rule type (GP-302 multiplier / GP-303 first_purchase /
	// cumulative_recharge); Milestone is the cumulative-recharge milestone index
	// (0 = not a milestone grant)
	RuleType  string `json:"rule_type"`
	Milestone int64  `json:"milestone"`
	Status    string `json:"status"`
	Snapshot  string `json:"snapshot"` // order + reward snapshot JSON (research §5)
	GrantedAt string `json:"granted_at"`
	CreatedAt string `json:"created_at"`
}

// RewardGrantModel is the reward grant ledger.
type RewardGrantModel struct {
	db *sql.DB
}

// NewRewardGrantModel constructs the ledger model.
func NewRewardGrantModel(db *sql.DB) *RewardGrantModel {
	return &RewardGrantModel{db: db}
}

// CreateTables creates the ledger table (SQLite first, fall back to MySQL on
// failure, same as GP-301; UNIQUE(order_id, activity_id) is the anchor of
// idempotent granting).
func (m *RewardGrantModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS reward_grants (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				order_id VARCHAR(64) NOT NULL,
				activity_id INTEGER NOT NULL,
				activity_version INTEGER NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				server_id INTEGER NOT NULL DEFAULT 0,
				role_id VARCHAR(128) NOT NULL DEFAULT '',
				account_id VARCHAR(64) NOT NULL,
				sku_id VARCHAR(128) NOT NULL DEFAULT '',
				paid_cents INTEGER NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL DEFAULT '',
				base_quantity INTEGER NOT NULL DEFAULT 0,
				extra_quantity INTEGER NOT NULL DEFAULT 0,
				total_quantity INTEGER NOT NULL DEFAULT 0,
				rate_mode VARCHAR(16) NOT NULL,
				rate_bp INTEGER NOT NULL,
				rule_type VARCHAR(16) NOT NULL DEFAULT 'multiplier',
				milestone INTEGER NOT NULL DEFAULT 0,
				status VARCHAR(16) NOT NULL DEFAULT 'granted',
				snapshot TEXT NOT NULL DEFAULT '',
				granted_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (order_id, activity_id, milestone)
			)`,
			`CREATE TABLE IF NOT EXISTS reward_grants (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				order_id VARCHAR(64) NOT NULL,
				activity_id BIGINT NOT NULL,
				activity_version BIGINT NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				server_id BIGINT NOT NULL DEFAULT 0,
				role_id VARCHAR(128) NOT NULL DEFAULT '',
				account_id VARCHAR(64) NOT NULL,
				sku_id VARCHAR(128) NOT NULL DEFAULT '',
				paid_cents BIGINT NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL DEFAULT '',
				base_quantity BIGINT NOT NULL DEFAULT 0,
				extra_quantity BIGINT NOT NULL DEFAULT 0,
				total_quantity BIGINT NOT NULL DEFAULT 0,
				rate_mode VARCHAR(16) NOT NULL,
				rate_bp BIGINT NOT NULL,
				rule_type VARCHAR(16) NOT NULL DEFAULT 'multiplier',
				milestone BIGINT NOT NULL DEFAULT 0,
				status VARCHAR(16) NOT NULL DEFAULT 'granted',
				snapshot TEXT NOT NULL,
				granted_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_order_activity_milestone (order_id, activity_id, milestone)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create reward grant table (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

const grantColumns = "id, order_id, activity_id, activity_version, game_id, server_id, role_id, account_id, sku_id, paid_cents, currency, base_quantity, extra_quantity, total_quantity, rate_mode, rate_bp, rule_type, milestone, status, snapshot, granted_at, created_at"

func scanGrant(g *RewardGrant) []any {
	return []any{&g.Id, &g.OrderId, &g.ActivityId, &g.ActivityVersion, &g.GameId,
		&g.ServerId, &g.RoleId, &g.AccountId, &g.SkuId, &g.PaidCents, &g.Currency,
		&g.BaseQuantity, &g.ExtraQuantity, &g.TotalQuantity, &g.RateMode, &g.RateBp,
		&g.RuleType, &g.Milestone,
		&g.Status, &g.Snapshot, &g.GrantedAt, &g.CreatedAt}
}

// InsertGrant inserts idempotently: a UNIQUE conflict is treated as already
// granted (created=false), not an error. SQLite INSERT OR IGNORE first, fall
// back to MySQL INSERT IGNORE on a syntax error (same pattern as the
// reconciliation statement).
func (m *RewardGrantModel) InsertGrant(g *RewardGrant) (bool, error) {
	now := nowUTC()
	g.CreatedAt = now
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO reward_grants (order_id, activity_id, activity_version, game_id, server_id, role_id, account_id, sku_id, paid_cents, currency, base_quantity, extra_quantity, total_quantity, rate_mode, rate_bp, rule_type, milestone, status, snapshot, granted_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.OrderId, g.ActivityId, g.ActivityVersion, g.GameId, g.ServerId, g.RoleId,
		g.AccountId, g.SkuId, g.PaidCents, g.Currency, g.BaseQuantity,
		g.ExtraQuantity, g.TotalQuantity, g.RateMode, g.RateBp, g.RuleType,
		g.Milestone, g.Status, g.Snapshot, g.GrantedAt, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			res, err = m.db.Exec(
				`INSERT IGNORE INTO reward_grants (order_id, activity_id, activity_version, game_id, server_id, role_id, account_id, sku_id, paid_cents, currency, base_quantity, extra_quantity, total_quantity, rate_mode, rate_bp, rule_type, milestone, status, snapshot, granted_at, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				g.OrderId, g.ActivityId, g.ActivityVersion, g.GameId, g.ServerId, g.RoleId,
				g.AccountId, g.SkuId, g.PaidCents, g.Currency, g.BaseQuantity,
				g.ExtraQuantity, g.TotalQuantity, g.RateMode, g.RateBp, g.RuleType,
				g.Milestone, g.Status, g.Snapshot, g.GrantedAt, now,
			)
		}
		if err != nil {
			return false, err
		}
	}
	created, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return created > 0, nil
}

// GetGrant fetches a single ledger row (idempotent replays return the
// already-granted fact).
func (m *RewardGrantModel) GetGrant(orderID string, activityID int64) (*RewardGrant, error) {
	row := m.db.QueryRow(
		`SELECT `+grantColumns+` FROM reward_grants WHERE order_id = ? AND activity_id = ?`,
		orderID, activityID)
	var g RewardGrant
	if err := row.Scan(scanGrant(&g)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrRewardGrantNotFound
		}
		return nil, err
	}
	return &g, nil
}

// ListGrants is the admin-side query (all filters optional; bounded to 100
// rows, id descending).
func (m *RewardGrantModel) ListGrants(activityID int64, orderID, gameID, accountID string) ([]RewardGrant, error) {
	where, args := []string{"1=1"}, []any{}
	if activityID > 0 {
		where = append(where, "activity_id = ?")
		args = append(args, activityID)
	}
	if orderID != "" {
		where = append(where, "order_id = ?")
		args = append(args, orderID)
	}
	if gameID != "" {
		where = append(where, "game_id = ?")
		args = append(args, gameID)
	}
	if accountID != "" {
		where = append(where, "account_id = ?")
		args = append(args, accountID)
	}
	rows, err := m.db.Query(
		`SELECT `+grantColumns+` FROM reward_grants WHERE `+strings.Join(where, " AND ")+
			` ORDER BY id DESC LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RewardGrant
	for rows.Next() {
		var g RewardGrant
		if err := rows.Scan(scanGrant(&g)...); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CountGrantsByUser counts granted rows for one user in one activity
// (consumes the per_user_count limit).
func (m *RewardGrantModel) CountGrantsByUser(activityID int64, accountID string) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM reward_grants WHERE activity_id = ? AND account_id = ? AND status = ?`,
		activityID, accountID, RewardStatusGranted).Scan(&n)
	return n, err
}

// CountGrantsByActivity counts total granted rows for one activity (consumes
// the global_count limit).
func (m *RewardGrantModel) CountGrantsByActivity(activityID int64) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM reward_grants WHERE activity_id = ? AND status = ?`,
		activityID, RewardStatusGranted).Scan(&n)
	return n, err
}

// SumGrantedPaidCents sums order amounts paid in an activity's granted
// (non-revoked) ledger (bookkeeping for budget_cents consumption).
// **Aggregated over deduplicated order ids**: one order can hit multiple
// milestones of this activity or multiple activities; the activity-effect
// measure is "order payments driven by grants", counting each order once
// (consistent with the reward_granted event amount basis of GP-402/F24).
// Revoked rows are excluded — revoking a milestone after a refund releases
// the budget it occupied.
func (m *RewardGrantModel) SumGrantedPaidCents(activityID int64) (int64, error) {
	var sum int64
	err := m.db.QueryRow(
		`SELECT COALESCE(SUM(c.cents), 0) FROM (
			 SELECT order_id, MAX(paid_cents) AS cents
			 FROM reward_grants
			 WHERE activity_id = ? AND status = ?
			 GROUP BY order_id
		 ) c`,
		activityID, RewardStatusGranted).Scan(&sum)
	return sum, err
}

// CountGrantsByUserRule counts granted rows of a given rule type for one user
// in one activity (the basis for judging first_purchase's grant-once
// globally rule).
func (m *RewardGrantModel) CountGrantsByUserRule(activityID int64, accountID, ruleType string) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM reward_grants WHERE activity_id = ? AND account_id = ? AND rule_type = ? AND status = ?`,
		activityID, accountID, ruleType, RewardStatusGranted).Scan(&n)
	return n, err
}

// ListGrantedCumulativeMilestones lists one user's granted (non-revoked)
// cumulative-recharge milestones in one activity.
func (m *RewardGrantModel) ListGrantedCumulativeMilestones(activityID int64, accountID string) ([]RewardGrant, error) {
	rows, err := m.db.Query(
		`SELECT `+grantColumns+` FROM reward_grants
		  WHERE activity_id = ? AND account_id = ? AND rule_type = ? AND status = ?
		  ORDER BY milestone ASC`,
		activityID, accountID, RuleTypeCumulative, RewardStatusGranted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RewardGrant
	for rows.Next() {
		var g RewardGrant
		if err := rows.Scan(scanGrant(&g)...); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// MarkGrantRevoked revokes a grant (cumulative recharge dropped below the
// milestone after a refund; the snapshot keeps the original grant fact; the
// ledger row has no updated_at, so revocation time is inferred from the
// original granted_at value plus the status).
func (m *RewardGrantModel) MarkGrantRevoked(id int64) error {
	_, err := m.db.Exec(
		`UPDATE reward_grants SET status = ? WHERE id = ?`,
		RewardStatusRevoked, id,
	)
	return err
}
