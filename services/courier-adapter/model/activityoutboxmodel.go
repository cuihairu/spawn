package model

// GP-303 backflow decision source outbox (locally persisted compensation):
// once a game session is issued successfully, the account × game activity
// fact is reported to promotions. The report lands in this table first and
// is re-dispatched on a schedule by the Relay — the activity fact is the
// only decision source for backflow users, so if it is dropped while
// promotions is briefly unreachable, the player's previous_active stays at
// the stale timestamp, the gap is overestimated at evaluation time, and
// the player is **misjudged as backflow** (wrong direction), hence it is
// persisted on the outbox convention (same shape as the channel
// attribution outbox).
//
// Replay safety: the promotions-side activity write advances conditionally
// (only incoming > last advances; out-of-order/duplicate replay is a
// no-op), so reporting the same fact twice does not change the decision.

import (
	"database/sql"
	"fmt"
	"time"
)

// Delivery status: pending awaiting report / delivered reported / dropped
// after retries are exhausted (kept as an auditable trace, never occupying
// the queue permanently).
const (
	ActivityOutboxPending   = "pending"
	ActivityOutboxDelivered = "delivered"
	ActivityOutboxDropped   = "dropped"
)

// ActivityOutboxRow a single player activity report intent (payload is the
// JSON report request body).
type ActivityOutboxRow struct {
	Id          int64  `json:"id"`
	ActKey      string `json:"act_key"`
	AccountId   string `json:"account_id"`
	GameId      string `json:"game_id"`
	ActiveAt    string `json:"active_at"`
	Payload     string `json:"payload"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt string `json:"next_retry_at"`
	DeliveredAt string `json:"delivered_at"`
	CreatedAt   string `json:"created_at"`
}

const activityOutboxColumns = "id, act_key, account_id, game_id, active_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at"

func scanActivityOutbox(r *ActivityOutboxRow) []any {
	return []any{&r.Id, &r.ActKey, &r.AccountId, &r.GameId, &r.ActiveAt, &r.Payload,
		&r.Status, &r.Attempts, &r.LastError, &r.NextRetryAt, &r.DeliveredAt, &r.CreatedAt}
}

// ActivityOutboxModel player activity report outbox data access.
type ActivityOutboxModel struct {
	db *sql.DB
}

func NewActivityOutboxModel(db *sql.DB) *ActivityOutboxModel {
	return &ActivityOutboxModel{db: db}
}

func (m *ActivityOutboxModel) CreateTables() error {
	_, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS player_activity_outbox (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		act_key       VARCHAR(160) NOT NULL UNIQUE,
		account_id    VARCHAR(64) NOT NULL DEFAULT '',
		game_id       VARCHAR(64) NOT NULL DEFAULT '',
		active_at     VARCHAR(40) NOT NULL DEFAULT '',
		payload       TEXT NOT NULL,
		status        VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts      INTEGER NOT NULL DEFAULT 0,
		last_error    VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at  VARCHAR(40) NOT NULL DEFAULT '',
		created_at    VARCHAR(40) NOT NULL
	)`)
	if err == nil {
		return nil
	}
	_, err2 := m.db.Exec(`CREATE TABLE IF NOT EXISTS player_activity_outbox (
		id            BIGINT PRIMARY KEY AUTO_INCREMENT,
		act_key       VARCHAR(160) NOT NULL UNIQUE,
		account_id    VARCHAR(64) NOT NULL DEFAULT '',
		game_id       VARCHAR(64) NOT NULL DEFAULT '',
		active_at     VARCHAR(40) NOT NULL DEFAULT '',
		payload       TEXT NOT NULL,
		status        VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts      INT NOT NULL DEFAULT 0,
		last_error    VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at  VARCHAR(40) NOT NULL DEFAULT '',
		created_at    VARCHAR(40) NOT NULL,
		KEY idx_activity_outbox_retry (status, next_retry_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err2 != nil {
		return fmt.Errorf("failed to create player activity outbox table (tried both SQLite and MySQL forms): %v", err2)
	}
	return nil
}

// Enqueue enqueues a player activity report intent (idempotent: act_key is
// unique, duplicates are ignored, and the existing failure backoff / attempt
// count is not reset). nextRetryAt is the earliest time a retry may start
// after the synchronous first delivery fails.
func (m *ActivityOutboxModel) Enqueue(actKey, accountID, gameID, activeAt, payload, nextRetryAt string) error {
	now := nowRFC3339()
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO player_activity_outbox (act_key, account_id, game_id, active_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
		 VALUES (?, ?, ?, ?, ?, 'pending', 0, '', ?, '', ?)`,
		actKey, accountID, gameID, activeAt, payload, nextRetryAt, now,
	)
	if err != nil {
		if _, err2 := m.db.Exec(
			`INSERT IGNORE INTO player_activity_outbox (act_key, account_id, game_id, active_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
			 VALUES (?, ?, ?, ?, ?, 'pending', 0, '', ?, '', ?)`,
			actKey, accountID, gameID, activeAt, payload, nextRetryAt, now,
		); err2 != nil {
			return err2
		}
	}
	return nil
}

// ListRetry returns rows due for reporting (pending with next_retry_at <=
// now, ascending by id, bounded).
func (m *ActivityOutboxModel) ListRetry(now string, limit int) ([]*ActivityOutboxRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := fmt.Sprintf(`SELECT %s FROM player_activity_outbox WHERE status = '%s' AND next_retry_at <= ? ORDER BY id ASC LIMIT %d`,
		activityOutboxColumns, ActivityOutboxPending, limit)
	rows, err := m.db.Query(q, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ActivityOutboxRow, 0, limit)
	for rows.Next() {
		var r ActivityOutboxRow
		if err := rows.Scan(scanActivityOutbox(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkDelivered report accepted (idempotent: only the pending → delivered
// transition).
func (m *ActivityOutboxModel) MarkDelivered(actKey, at string) error {
	_, err := m.db.Exec(
		`UPDATE player_activity_outbox SET status = ?, delivered_at = ? WHERE act_key = ? AND status = ?`,
		ActivityOutboxDelivered, at, actKey, ActivityOutboxPending,
	)
	return err
}

// MarkFailed records one re-dispatch failure: attempts is overwritten, and
// the next retry time comes from the caller-supplied backoff.
func (m *ActivityOutboxModel) MarkFailed(actKey string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE player_activity_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE act_key = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, actKey, ActivityOutboxPending,
	)
	return err
}

// MarkDropped retries exhausted: mark dropped and keep the trace (no more
// re-dispatch, still auditable).
func (m *ActivityOutboxModel) MarkDropped(actKey string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE player_activity_outbox SET status = ?, attempts = ?, last_error = ? WHERE act_key = ?`,
		ActivityOutboxDropped, attempts, lastErr, actKey,
	)
	return err
}

// Prune cleans up rows already in a terminal state: delivered by
// delivered_at, dropped by created_at (both removed when earlier than
// before); returns the number of rows deleted.
func (m *ActivityOutboxModel) Prune(before string) (int64, error) {
	res, err := m.db.Exec(
		`DELETE FROM player_activity_outbox WHERE (status = ? AND delivered_at <> '' AND delivered_at < ?) OR (status = ? AND created_at < ?)`,
		ActivityOutboxDelivered, before, ActivityOutboxDropped, before,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
