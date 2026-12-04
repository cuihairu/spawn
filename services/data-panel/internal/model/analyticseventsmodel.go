package model

// GP-402 analytics event domain (F24): platform-level fact events (register/active/download/
// payment/reward grant/refund) append-only writes + metric aggregation. Explicitly separate
// from the player stats domain (player_stats, read-only display from the player's perspective):
// this domain is the analytics data plane, server-side fact writes only (S2S ingestion with
// event_id idempotency), and amount fields always come from the service that produced the fact
// (billing reconciles against transaction facts; clients cannot report amounts).

import (
	"database/sql"
	"fmt"
	"strings"
)

// Event type taxonomy (F24): register = registration, login = active (a login is an active
// heartbeat), download = package download, order_paid = payment success, refund_requested =
// refund request (executor not wired yet; the EXECUTED event waits for the Courier refund
// endpoint), reward_granted = campaign reward grant.
const (
	EventRegister        = "register"
	EventLogin           = "login"
	EventDownload        = "download"
	EventOrderPaid       = "order_paid"
	EventRefundRequested = "refund_requested"
	EventRewardGranted   = "reward_granted"
	// defaultEventCurrency is the platform default currency: events with an empty currency
	// (legacy/currency-less events) are merged under it, so historical rows and current rows
	// do not split into two rows in reconciliation/overview.
	defaultEventCurrency = "CNY"
)

var eventTypes = map[string]bool{
	EventRegister: true, EventLogin: true, EventDownload: true,
	EventOrderPaid: true, EventRefundRequested: true, EventRewardGranted: true,
}

// ValidEventType is the event type allowlist (validated on ingestion; unknown types rejected).
func ValidEventType(t string) bool { return eventTypes[t] }

// AnalyticsEvent is a single platform fact event (event_id is the idempotency anchor;
// duplicate ingestion is ignored).
type AnalyticsEvent struct {
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	UserId      int64  `json:"user_id"`
	GameId      string `json:"game_id"`
	ActivityId  int64  `json:"activity_id"`
	OrderId     string `json:"order_id"`
	AmountCents int64  `json:"amount_cents"`
	// Currency is the GP-402 fact event currency (ISO 4217, e.g. CNY); only events that carry
	// an amount (order_paid/refund_requested/reward_granted) have a value, empty = platform default currency.
	// Cross-border multi-currency GMV is bucketed by this, avoiding mixing amounts across currencies.
	Currency string `json:"currency"`
	// Channel is the GP-403 channel identifier (single-level channel code, e.g. a promotion
	// channel of my-app.com). Register/download and other events may carry a channel, used for
	// per-channel funnel views; empty = unattributed/organic traffic.
	Channel string `json:"channel"`
	// PartnerId is the GP-404 partner attribution (the producing side settles it from the order
	// projection; used for row-level isolation of the partner self-service data plane: only count
	// events under the partner). 0 = unlabeled (platform-level event).
	PartnerId  int64  `json:"partner_id"`
	OccurredAt string `json:"occurred_at"` // RFC3339; empty means the ingestion side fills in the current time
}

// TypeCounts is a per-type count (intermediate row for metric queries).
type TypeCounts struct {
	EventType string
	Events    int64
	Users     int64
	Amount    int64
}

// GameTypeRow is an aggregation row by (game_id, event_type) (used for partner self-service
// drill-down details); Amount counts only order_paid (consistent with PartnerOverview).
type GameTypeRow struct {
	GameId    string
	EventType string
	Events    int64
	Users     int64
	Amount    int64
}

// OverviewRow is an analytics overview row: counts/users/amounts aggregated by event type.
type OverviewRow struct {
	From    string       `json:"from"`
	To      string       `json:"to"`
	GameId  string       `json:"game_id,omitempty"`
	ByTypes []TypeCounts `json:"by_types"`
}

// DailyUserPair is retention computation input: distinct active users on a given day
// (the date is the first 10 chars of occurred_at).
type DailyUserPair struct {
	Day    string
	UserId int64
}

// DailyCount is a per-day aggregation row (trend semantics): day is YYYY-MM-DD, Users counts
// only distinct users with user_id>0 (anonymous events have no user semantics).
type DailyCount struct {
	Day    string
	Events int64
	Users  int64
}

// ActivityEffectRow is activity effect (F24): event-fact semantics by activity_id.
// reward_cents = the total amount reported by reward_granted events, i.e. the total paid on
// the orders corresponding to this activity's grants (activity-driven GMV / ROI semantics);
// this field does not participate in billing reconciliation aggregation (reconciliation counts
// only order_paid / refund_requested).
type ActivityEffectRow struct {
	ActivityId   int64 `json:"activity_id"`
	Grants       int64 `json:"grants"`
	Participants int64 `json:"participants"`
	RewardCents  int64 `json:"reward_cents"`
}

// ChannelEffectRow is a channel effect row (F22 channel package tracking/attribution semantics,
// GP-403): registrations and paid amounts aggregated by channel identifier. An empty channel
// string means organic traffic (unattributed).
type ChannelEffectRow struct {
	Channel       string `json:"channel"`
	Registrations int64  `json:"registrations"`
	Users         int64  `json:"users"`
	PaidCents     int64  `json:"paid_cents"`
}

// ReconciliationRow is a billing reconciliation row (reconciles against transaction facts, F24):
// paid/refund event amounts and counts aggregated by game; comparing against the payments
// statement (order_projection facts) reconciles them (both sides derive from the same payment
// fact; the event side is only a forwarded copy).
type ReconciliationRow struct {
	GameId string `json:"game_id"`
	// Currency bucketing (GP-402): empty currency is merged under the platform default CNY;
	// with multiple currencies rows split by currency, avoiding mixing amounts across currencies
	// into one GMV.
	Currency    string `json:"currency"`
	PaidCount   int64  `json:"paid_count"`
	PaidCents   int64  `json:"paid_cents"`
	RefundCount int64  `json:"refund_count"`
	RefundCents int64  `json:"refund_cents"`
}

// AnalyticsStore is the analytics event store interface.
type AnalyticsStore interface {
	CreateAnalyticsTable() error
	IngestEvents(events []*AnalyticsEvent, now string) (int, error)
	Overview(eventTypes []string, from, to, gameId string) ([]TypeCounts, error)
	DailyActiveUsers(eventType string, from, to string) ([]DailyUserPair, error)
	ActivityEffect(activityId int64) (*ActivityEffectRow, error)
	Reconciliation(from, to string) ([]ReconciliationRow, error)
	ChannelEffect(from, to string, gameId string) ([]ChannelEffectRow, error)
	// PartnerOverview is partner self-service data (GP-404): events matching partner_id within
	// the period, aggregated by event type; when gameIds is non-empty, narrow further by game id
	// (the partner's game list).
	PartnerOverview(from, to string, partnerID int64, gameIds []string) ([]TypeCounts, error)
	// PartnerDailyTrend is partner self-service trend (GP-404): event volume and distinct user
	// count aggregated by day, row-level isolation the same as PartnerOverview (gameIds first,
	// fall back to partner_id).
	PartnerDailyTrend(from, to string, partnerID int64, gameIds []string) ([]DailyCount, error)
	// PartnerDailyActiveUsers is partner self-service retention input: distinct (date, user)
	// pairs for a given event type within the period, row-level isolation the same as
	// PartnerOverview; passing an empty eventType means all event types (used for deduplicating
	// users in weekly trends).
	PartnerDailyActiveUsers(eventType, from, to string, partnerID int64, gameIds []string) ([]DailyUserPair, error)
	// PartnerByGame is partner self-service drill-down by game (GP-404): event volume/distinct
	// users/paid amount aggregated by (game_id, event_type), row-level isolation the same as
	// PartnerOverview.
	PartnerByGame(from, to string, partnerID int64, gameIds []string) ([]GameTypeRow, error)
}

var _ AnalyticsStore = (*AnalyticsEventsModel)(nil)

// AnalyticsEventsModel is the analytics event model; append-only writes + aggregate reads,
// connection pool clamped to 1 (SQLite single writer, same as the player stats domain).
type AnalyticsEventsModel struct {
	db *sql.DB
}

// NewAnalyticsEventsModel creates the analytics event model.
func NewAnalyticsEventsModel(db *sql.DB) *AnalyticsEventsModel {
	db.SetMaxOpenConns(1)
	return &AnalyticsEventsModel{db: db}
}

// CreateAnalyticsTable creates the events table (idempotent; SQLite first, fall back to MySQL).
func (m *AnalyticsEventsModel) CreateAnalyticsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS platform_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			event_id VARCHAR(64) NOT NULL,
			event_type VARCHAR(32) NOT NULL,
			user_id INTEGER NOT NULL DEFAULT 0,
			game_id VARCHAR(64) NOT NULL DEFAULT '',
			activity_id INTEGER NOT NULL DEFAULT 0,
			order_id VARCHAR(64) NOT NULL DEFAULT '',
			amount_cents INTEGER NOT NULL DEFAULT 0,
			currency VARCHAR(8) NOT NULL DEFAULT '',
			channel VARCHAR(64) NOT NULL DEFAULT '',
			partner_id INTEGER NOT NULL DEFAULT 0,
			occurred_at VARCHAR(32) NOT NULL,
			created_at VARCHAR(32) NOT NULL,
			UNIQUE (event_id)
		)
	`
	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS platform_events (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				event_id VARCHAR(64) NOT NULL,
				event_type VARCHAR(32) NOT NULL,
				user_id BIGINT NOT NULL DEFAULT 0,
				game_id VARCHAR(64) NOT NULL DEFAULT '',
				activity_id BIGINT NOT NULL DEFAULT 0,
				order_id VARCHAR(64) NOT NULL DEFAULT '',
				amount_cents BIGINT NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL DEFAULT '',
				channel VARCHAR(64) NOT NULL DEFAULT '',
				partner_id BIGINT NOT NULL DEFAULT 0,
				occurred_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_event_id (event_id),
				KEY idx_events_type_time (event_type, occurred_at),
				KEY idx_events_game_time (game_id, occurred_at),
				KEY idx_events_user_time (user_id, occurred_at),
				KEY idx_events_activity (activity_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create platform events table (tried both SQLite and MySQL forms): %w", err)
		}
		// SQLite-side indexes (IF NOT EXISTS dialect-compatible)
		for _, idx := range []string{
			`CREATE INDEX IF NOT EXISTS idx_events_type_time ON platform_events (event_type, occurred_at)`,
			`CREATE INDEX IF NOT EXISTS idx_events_game_time ON platform_events (game_id, occurred_at)`,
			`CREATE INDEX IF NOT EXISTS idx_events_user_time ON platform_events (user_id, occurred_at)`,
			`CREATE INDEX IF NOT EXISTS idx_events_activity ON platform_events (activity_id)`,
			`CREATE INDEX IF NOT EXISTS idx_events_channel_time ON platform_events (channel, occurred_at)`,
			`CREATE INDEX IF NOT EXISTS idx_events_partner_time ON platform_events (partner_id, occurred_at)`,
		} {
			if _, err := m.db.Exec(idx); err != nil {
				return fmt.Errorf("failed to create platform events index: %w", err)
			}
		}
		return nil
	}
	// The SQLite table-creation success path also adds the indexes
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS idx_events_type_time ON platform_events (event_type, occurred_at)`,
		`CREATE INDEX IF NOT EXISTS idx_events_game_time ON platform_events (game_id, occurred_at)`,
		`CREATE INDEX IF NOT EXISTS idx_events_user_time ON platform_events (user_id, occurred_at)`,
		`CREATE INDEX IF NOT EXISTS idx_events_activity ON platform_events (activity_id)`,
		`CREATE INDEX IF NOT EXISTS idx_events_channel_time ON platform_events (channel, occurred_at)`,
	} {
		if _, err := m.db.Exec(idx); err != nil {
			return fmt.Errorf("failed to create platform events index: %w", err)
		}
	}
	// Backfill columns for existing databases (GP-403 channel identifier, GP-404 partner
	// attribution): CREATE TABLE IF NOT EXISTS does not add columns to an existing table, so add
	// each with a single ALTER (a column that already exists is treated as success and does not
	// block startup).
	if err := m.migrateChannelColumn(); err != nil {
		return err
	}
	if err := m.migratePartnerColumn(); err != nil {
		return err
	}
	return m.migrateCurrencyColumn()
}

// migrateChannelColumn adds the channel column to an existing platform_events table (idempotent;
// enumerate via SQLite PRAGMA / MySQL SHOW COLUMNS, skip on enumeration failure without blocking).
func (m *AnalyticsEventsModel) migrateChannelColumn() error {
	has := false
	const name = "channel"
	// SQLite: PRAGMA table_info (column 2 is the column name)
	if rows, err := m.db.Query(`PRAGMA table_info(platform_events)`); err == nil {
		has = columnPresent(rows, 1, name)
		rows.Close()
	} else if rows, err := m.db.Query(`SHOW COLUMNS FROM platform_events`); err == nil {
		// MySQL: SHOW COLUMNS (column 1 is the column name)
		has = columnPresent(rows, 0, name)
		rows.Close()
	}
	if has {
		return nil
	}
	if _, err := m.db.Exec(`ALTER TABLE platform_events ADD COLUMN channel VARCHAR(64) NOT NULL DEFAULT ''`); err != nil {
		// Column already exists (concurrency) or dialect difference: ignore, do not block
	}
	return nil
}

// migratePartnerColumn adds the partner_id column to an existing platform_events table (the
// row-level isolation key of the GP-404 partner self-service data plane; idempotent, skip on
// enumeration failure without blocking).
func (m *AnalyticsEventsModel) migratePartnerColumn() error {
	has := false
	const name = "partner_id"
	if rows, err := m.db.Query(`PRAGMA table_info(platform_events)`); err == nil {
		has = columnPresent(rows, 1, name)
		rows.Close()
	} else if rows, err := m.db.Query(`SHOW COLUMNS FROM platform_events`); err == nil {
		has = columnPresent(rows, 0, name)
		rows.Close()
	}
	if has {
		return nil
	}
	if _, err := m.db.Exec(`ALTER TABLE platform_events ADD COLUMN partner_id INTEGER NOT NULL DEFAULT 0`); err != nil {
		// Column already exists (concurrency) or dialect difference: ignore, do not block
	}
	return nil
}

// migrateCurrencyColumn adds the currency column to an existing platform_events table (GP-402
// cross-border multi-currency GMV; idempotent, skip on enumeration failure without blocking).
func (m *AnalyticsEventsModel) migrateCurrencyColumn() error {
	has := false
	const name = "currency"
	if rows, err := m.db.Query(`PRAGMA table_info(platform_events)`); err == nil {
		has = columnPresent(rows, 1, name)
		rows.Close()
	} else if rows, err := m.db.Query(`SHOW COLUMNS FROM platform_events`); err == nil {
		has = columnPresent(rows, 0, name)
		rows.Close()
	}
	if has {
		return nil
	}
	if _, err := m.db.Exec(`ALTER TABLE platform_events ADD COLUMN currency VARCHAR(8) NOT NULL DEFAULT ''`); err != nil {
		// Column already exists (concurrency) or dialect difference: ignore, do not block
	}
	return nil
}

// columnPresent determines whether a column exists by its position in the column enumeration
// result. nameCol is the index of the column-name column (PRAGMA table_info=1, SHOW COLUMNS=0).
func columnPresent(rows *sql.Rows, nameCol int, name string) bool {
	for rows.Next() {
		cols, err := rows.Columns()
		if err != nil || nameCol >= len(cols) {
			return false
		}
		vals := make([]any, len(cols))
		for i := range vals {
			vals[i] = new(sql.NullString)
		}
		if err := rows.Scan(vals...); err != nil {
			return false
		}
		if ns, ok := vals[nameCol].(*sql.NullString); ok && ns.String == name {
			return true
		}
	}
	return false
}

// IngestEvents batch ingestion (event_id idempotent: duplicates ignore the whole row). Row-by-row
// INSERT OR IGNORE (SQLite) → on failure fall back to INSERT IGNORE (MySQL); returns the number
// of rows actually added. Event time gaps are filled by the caller with now (ingestion time); the
// amount domain is not validated at this layer (S2S facts are the producer's responsibility; the
// handler side only does type/field hygiene checks).
func (m *AnalyticsEventsModel) IngestEvents(events []*AnalyticsEvent, now string) (int, error) {
	accepted := 0
	for _, e := range events {
		occurred := e.OccurredAt
		if occurred == "" {
			occurred = now
		}
		var res sql.Result
		var err error
		res, err = m.db.Exec(
			`INSERT OR IGNORE INTO platform_events (event_id, event_type, user_id, game_id, activity_id, order_id, amount_cents, currency, channel, partner_id, occurred_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.EventId, e.EventType, e.UserId, e.GameId, e.ActivityId, e.OrderId, e.AmountCents, e.Currency, e.Channel, e.PartnerId, occurred, now,
		)
		if err != nil {
			if !strings.Contains(err.Error(), "syntax") && !strings.Contains(err.Error(), "near") {
				return accepted, fmt.Errorf("failed to write platform event: %w", err)
			}
			res, err = m.db.Exec(
				`INSERT IGNORE INTO platform_events (event_id, event_type, user_id, game_id, activity_id, order_id, amount_cents, currency, channel, partner_id, occurred_at, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				e.EventId, e.EventType, e.UserId, e.GameId, e.ActivityId, e.OrderId, e.AmountCents, e.Currency, e.Channel, e.PartnerId, occurred, now,
			)
			if err != nil {
				return accepted, fmt.Errorf("failed to write platform event: %w", err)
			}
		}
		if n, _ := res.RowsAffected(); n == 1 {
			accepted++
		}
	}
	return accepted, nil
}

// Overview aggregates by event type within the period (empty types = all known types; empty
// game_id = all games). Pure aggregation SQL is identical on both dialects (COUNT/SUM/CASE);
// amounts are meaningful only for events that carry an amount.
func (m *AnalyticsEventsModel) Overview(typesFilter []string, from, to, gameId string) ([]TypeCounts, error) {
	q := `SELECT event_type, COUNT(*), COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END), COALESCE(SUM(amount_cents), 0)
		  FROM platform_events WHERE occurred_at >= ? AND occurred_at <= ?`
	args := []any{from, to}
	if gameId != "" {
		q += ` AND game_id = ?`
		args = append(args, gameId)
	}
	if len(typesFilter) > 0 {
		q += ` AND event_type IN (` + placeholders(len(typesFilter)) + `)`
		for _, t := range typesFilter {
			args = append(args, t)
		}
	}
	q += ` GROUP BY event_type ORDER BY event_type`
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate platform events: %w", err)
	}
	defer rows.Close()
	out := make([]TypeCounts, 0, 8)
	for rows.Next() {
		var r TypeCounts
		if err := rows.Scan(&r.EventType, &r.Events, &r.Users, &r.Amount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DailyActiveUsers returns distinct (date, user) pairs for a given event type within the period
// (portable input for retention computation; the date is the first 10 chars of occurred_at, and
// RFC3339 lexicographic order matches chronological order). Events with user_id <= 0 do not
// participate (anonymous events have no retention semantics).
func (m *AnalyticsEventsModel) DailyActiveUsers(eventType, from, to string) ([]DailyUserPair, error) {
	rows, err := m.db.Query(
		`SELECT DISTINCT substr(occurred_at, 1, 10), user_id FROM platform_events
		 WHERE event_type = ? AND user_id > 0 AND occurred_at >= ? AND occurred_at <= ? ORDER BY 1, 2`,
		eventType, from, to,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query daily active user pairs: %w", err)
	}
	defer rows.Close()
	out := make([]DailyUserPair, 0, 64)
	for rows.Next() {
		var p DailyUserPair
		if err := rows.Scan(&p.Day, &p.UserId); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ActivityEffect activity effect: reward event facts (count/participants/reward amount).
func (m *AnalyticsEventsModel) ActivityEffect(activityId int64) (*ActivityEffectRow, error) {
	row := m.db.QueryRow(
		`SELECT COUNT(*), COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END), COALESCE(SUM(amount_cents), 0)
		 FROM platform_events WHERE activity_id = ? AND event_type = ?`,
		activityId, EventRewardGranted,
	)
	var r ActivityEffectRow
	if err := row.Scan(&r.Grants, &r.Participants, &r.RewardCents); err != nil {
		return nil, fmt.Errorf("failed to aggregate activity effect: %w", err)
	}
	r.ActivityId = activityId
	return &r, nil
}

// Reconciliation billing reconciliation aggregation: paid/refund event counts and amounts by
// game within the period.
func (m *AnalyticsEventsModel) Reconciliation(from, to string) ([]ReconciliationRow, error) {
	// GP-402 currency bucketing: empty currency (legacy events/currency-less) is merged under the
	// platform default currency, so historical rows and current rows do not split into two rows;
	// cross-border events form rows under their own currency, and amounts across currencies are
	// not mixed into one GMV.
	rows, err := m.db.Query(
		`SELECT game_id,
			COALESCE(NULLIF(currency, ''), '`+defaultEventCurrency+`') AS currency,
			COALESCE(SUM(CASE WHEN event_type = '`+EventOrderPaid+`' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN event_type = '`+EventOrderPaid+`' THEN amount_cents ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN event_type = '`+EventRefundRequested+`' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN event_type = '`+EventRefundRequested+`' THEN amount_cents ELSE 0 END), 0)
		 FROM platform_events
		 WHERE event_type IN ('`+EventOrderPaid+`','`+EventRefundRequested+`') AND occurred_at >= ? AND occurred_at <= ?
		 GROUP BY game_id, COALESCE(NULLIF(currency, ''), '`+defaultEventCurrency+`')
		 ORDER BY game_id, COALESCE(NULLIF(currency, ''), '`+defaultEventCurrency+`')`,
		from, to,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate reconciliation: %w", err)
	}
	defer rows.Close()
	out := make([]ReconciliationRow, 0, 8)
	for rows.Next() {
		var r ReconciliationRow
		if err := rows.Scan(&r.GameId, &r.Currency, &r.PaidCount, &r.PaidCents, &r.RefundCount, &r.RefundCents); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ChannelEffect channel effect (F22/GP-403): registrations and paid amounts aggregated by
// channel identifier within the period. Rows with an empty channel string are organic traffic
// (registrations without a channel). When gameId is non-empty only that game is counted.
func (m *AnalyticsEventsModel) ChannelEffect(from, to string, gameId string) ([]ChannelEffectRow, error) {
	// Aggregation columns must be explicitly aliased: the column names ORDER BY depends on are
	// only recognized as AS aliases in SQLite (bare COUNT/SUM expressions have no column name and
	// report no such column); the same applies on MySQL.
	q := `SELECT channel,
			COUNT(CASE WHEN event_type = '` + EventRegister + `' THEN 1 END) AS registrations,
			COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END) AS users,
			COALESCE(SUM(CASE WHEN event_type = '` + EventOrderPaid + `' THEN amount_cents ELSE 0 END), 0) AS paid_cents
		 FROM platform_events
		 WHERE event_type IN ('` + EventRegister + `','` + EventOrderPaid + `') AND occurred_at >= ? AND occurred_at <= ?`
	args := []any{from, to}
	if gameId != "" {
		q += ` AND game_id = ?`
		args = append(args, gameId)
	}
	q += ` GROUP BY channel ORDER BY registrations DESC, channel`
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate channel effect: %w", err)
	}
	defer rows.Close()
	out := make([]ChannelEffectRow, 0, 8)
	for rows.Next() {
		var r ChannelEffectRow
		if err := rows.Scan(&r.Channel, &r.Registrations, &r.Users, &r.PaidCents); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// PartnerOverview partner self-service data aggregation (GP-404 F12): events attributed within
// the period aggregated by type (register/active/download/payment). The row-level isolation key
// is either/or, preferring gameIds:
//   - gameIds non-empty (recommended): narrow by the partner's game ids — game→partner
//     attribution is the single source of truth in game-catalog, so platform-level events
//     without partner_id such as register/active/download can also be attributed correctly by game;
//   - otherwise match by partner_id (settled by the producer, covers only events already labeled
//     with attribution).
//
// Both empty → empty result (do not return whole-platform data).
//
// Placeholder semantics note (same pitfall as ChannelStats): the ? in this query appears only in
// WHERE, and the placeholders expanded for gameIds are appended in argument order, never
// appearing before the argument text.
func (m *AnalyticsEventsModel) PartnerOverview(from, to string, partnerID int64, gameIds []string) ([]TypeCounts, error) {
	var q string
	var args []any
	if len(gameIds) > 0 {
		q = `SELECT event_type, COUNT(*) AS events,
				COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END) AS users,
				COALESCE(SUM(CASE WHEN event_type = '` + EventOrderPaid + `' THEN amount_cents ELSE 0 END), 0) AS amount_cents
			 FROM platform_events
			 WHERE game_id IN (` + placeholders(len(gameIds)) + `) AND occurred_at >= ? AND occurred_at <= ?`
		args = make([]any, 0, len(gameIds)+2)
		for _, g := range gameIds {
			args = append(args, g)
		}
		args = append(args, from, to)
	} else if partnerID > 0 {
		q = `SELECT event_type, COUNT(*) AS events,
				COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END) AS users,
				COALESCE(SUM(CASE WHEN event_type = '` + EventOrderPaid + `' THEN amount_cents ELSE 0 END), 0) AS amount_cents
			 FROM platform_events
			 WHERE partner_id = ? AND occurred_at >= ? AND occurred_at <= ?`
		args = []any{partnerID, from, to}
	} else {
		return nil, nil
	}
	q += ` GROUP BY event_type ORDER BY event_type`
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate partner data: %w", err)
	}
	defer rows.Close()
	out := make([]TypeCounts, 0, 8)
	for rows.Next() {
		var r TypeCounts
		if err := rows.Scan(&r.EventType, &r.Events, &r.Users, &r.Amount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// partnerScope is the row-level isolation WHERE fragment: the partner's game list takes
// precedence (game→partner attribution is the single source of truth, so platform-level events
// without partner_id can also be attributed correctly by game); when the partner has no games,
// fall back to partner_id matching; when both are empty return ok=false (the caller treats it as
// an empty set).
func partnerScope(gameIds []string, partnerID int64) (string, []any, bool) {
	if len(gameIds) > 0 {
		args := make([]any, 0, len(gameIds))
		for _, g := range gameIds {
			args = append(args, g)
		}
		return "game_id IN (" + placeholders(len(gameIds)) + ")", args, true
	}
	if partnerID > 0 {
		return "partner_id = ?", []any{partnerID}, true
	}
	return "", nil, false
}

// PartnerDailyTrend partner self-service trend (GP-404): event volume and distinct user count
// aggregated by day within the period, row-level isolation the same as PartnerOverview (gameIds
// first, fall back to partner_id). The date is the first 10 chars of occurred_at (fixed-width
// RFC3339, lexicographic order = chronological order).
func (m *AnalyticsEventsModel) PartnerDailyTrend(from, to string, partnerID int64, gameIds []string) ([]DailyCount, error) {
	scope, scopeArgs, ok := partnerScope(gameIds, partnerID)
	if !ok {
		return nil, nil
	}
	args := make([]any, 0, len(scopeArgs)+2)
	args = append(args, scopeArgs...)
	args = append(args, from, to)
	rows, err := m.db.Query(
		`SELECT substr(occurred_at, 1, 10) AS day, COUNT(*),
			COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END)
		 FROM platform_events WHERE `+scope+` AND occurred_at >= ? AND occurred_at <= ?
		 GROUP BY day ORDER BY day`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate partner trend: %w", err)
	}
	defer rows.Close()
	out := make([]DailyCount, 0, 64)
	for rows.Next() {
		var r DailyCount
		if err := rows.Scan(&r.Day, &r.Events, &r.Users); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PartnerDailyActiveUsers partner self-service retention input (GP-404): distinct (date, user)
// pairs for a given event type within the period, row-level isolation the same as
// PartnerOverview. Events with user_id <= 0 do not participate (anonymous events have no
// retention semantics). Passing an empty eventType means all event types.
func (m *AnalyticsEventsModel) PartnerDailyActiveUsers(eventType, from, to string, partnerID int64, gameIds []string) ([]DailyUserPair, error) {
	scope, scopeArgs, ok := partnerScope(gameIds, partnerID)
	if !ok {
		return nil, nil
	}
	args := make([]any, 0, len(scopeArgs)+3)
	q := `SELECT DISTINCT substr(occurred_at, 1, 10), user_id FROM platform_events
		 WHERE user_id > 0 AND `
	if eventType != "" {
		q = `SELECT DISTINCT substr(occurred_at, 1, 10), user_id FROM platform_events
		 WHERE event_type = ? AND user_id > 0 AND `
		args = append(args, eventType)
	}
	args = append(args, scopeArgs...)
	args = append(args, from, to)
	q += scope + ` AND occurred_at >= ? AND occurred_at <= ? ORDER BY 1, 2`
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query partner daily active user pairs: %w", err)
	}
	defer rows.Close()
	out := make([]DailyUserPair, 0, 64)
	for rows.Next() {
		var p DailyUserPair
		if err := rows.Scan(&p.Day, &p.UserId); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PartnerByGame partner self-service drill-down by game (GP-404): event volume/distinct
// users/paid amount aggregated by (game_id, event_type) (Amount counts only order_paid, same
// semantics as PartnerOverview), row-level isolation the same (gameIds first, fall back to
// partner_id).
func (m *AnalyticsEventsModel) PartnerByGame(from, to string, partnerID int64, gameIds []string) ([]GameTypeRow, error) {
	scope, scopeArgs, ok := partnerScope(gameIds, partnerID)
	if !ok {
		return nil, nil
	}
	args := make([]any, 0, len(scopeArgs)+2)
	args = append(args, scopeArgs...)
	args = append(args, from, to)
	rows, err := m.db.Query(
		`SELECT game_id, event_type, COUNT(*),
			COUNT(DISTINCT CASE WHEN user_id > 0 THEN user_id END),
			COALESCE(SUM(CASE WHEN event_type = '`+EventOrderPaid+`' THEN amount_cents ELSE 0 END), 0)
		 FROM platform_events WHERE `+scope+` AND occurred_at >= ? AND occurred_at <= ?
		 GROUP BY game_id, event_type ORDER BY game_id, event_type`, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate partner by game: %w", err)
	}
	defer rows.Close()
	out := make([]GameTypeRow, 0, 16)
	for rows.Next() {
		var r GameTypeRow
		if err := rows.Scan(&r.GameId, &r.EventType, &r.Events, &r.Users, &r.Amount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
