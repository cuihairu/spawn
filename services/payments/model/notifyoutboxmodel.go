package model

// GP-404 business notification delivery outbox (local persistent
// compensation): when community is briefly unreachable while flowing
// settlement-difference dispute review results back to partners, persist to
// this table first (at-least-once) and re-deliver with a scheduled Relay.
// Re-delivery safety is guaranteed by the community-side notifications table
// UNIQUE(user_id, actor_id, type, target_id) — replaying the same batch
// silently ignores users already persisted via INSERT OR IGNORE and only
// fills in missing users, producing no duplicate inbox messages. The outbox
// is only a delivery queue and takes no part in the reconciliation/dispute
// handling main flow. (Same shape as game-catalog/notifyoutboxmodel.go.)

import (
	"database/sql"
	"fmt"
)

// Delivery status: pending = awaiting delivery / delivered = sent /
// dropped = retries exhausted and discarded (kept as an audit trail, does not
// occupy the queue forever).
const (
	NotifyOutboxPending   = "pending"
	NotifyOutboxDelivered = "delivered"
	NotifyOutboxDropped   = "dropped"
)

// NotifyOutboxRow is a single pending/delivered business notification (payload
// is the raw Notification JSON; Relay re-delivers them one by one).
type NotifyOutboxRow struct {
	Id          int64  `json:"id"`
	NotifyKey   string `json:"notify_key"`
	NotifyType  string `json:"notify_type"`
	Payload     string `json:"payload"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt string `json:"next_retry_at"`
	DeliveredAt string `json:"delivered_at"`
	CreatedAt   string `json:"created_at"`
}

const notifyOutboxColumns = "id, notify_key, notify_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at"

func scanNotifyOutbox(r *NotifyOutboxRow) []any {
	return []any{&r.Id, &r.NotifyKey, &r.NotifyType, &r.Payload, &r.Status, &r.Attempts,
		&r.LastError, &r.NextRetryAt, &r.DeliveredAt, &r.CreatedAt}
}

// NotifyOutboxModel is the business notification outbox data access.
type NotifyOutboxModel struct {
	db *sql.DB
}

func NewNotifyOutboxModel(db *sql.DB) *NotifyOutboxModel {
	return &NotifyOutboxModel{db: db}
}

func (m *NotifyOutboxModel) CreateTables() error {
	_, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS notify_outbox (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		notify_key VARCHAR(64) NOT NULL UNIQUE,
		notify_type VARCHAR(32) NOT NULL,
		payload TEXT NOT NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts INTEGER NOT NULL DEFAULT 0,
		last_error VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at VARCHAR(32) NOT NULL DEFAULT '',
		created_at VARCHAR(32) NOT NULL
	)`)
	if err == nil {
		return nil
	}
	_, err2 := m.db.Exec(`CREATE TABLE IF NOT EXISTS notify_outbox (
		id BIGINT PRIMARY KEY AUTO_INCREMENT,
		notify_key VARCHAR(64) NOT NULL UNIQUE,
		notify_type VARCHAR(32) NOT NULL,
		payload TEXT NOT NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts INT NOT NULL DEFAULT 0,
		last_error VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at VARCHAR(32) NOT NULL DEFAULT '',
		created_at VARCHAR(32) NOT NULL,
		KEY idx_notify_outbox_retry (status, next_retry_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err2 != nil {
		return fmt.Errorf("failed to create notify outbox table (tried both SQLite and MySQL forms): %v", err2)
	}
	return nil
}

// Enqueue queues a notification (idempotent: notify_key is unique; duplicate
// enqueues are ignored and do not reset existing failure backoff/attempt
// counts). nextRetryAt is the earliest re-delivery time after the synchronous
// first delivery attempt fails.
func (m *NotifyOutboxModel) Enqueue(notifyKey, notifyType, payload, nextRetryAt string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO notify_outbox (notify_key, notify_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
		 VALUES (?, ?, ?, 'pending', 0, '', ?, '', ?)`,
		notifyKey, notifyType, payload, nextRetryAt, now,
	)
	if err != nil {
		if _, err2 := m.db.Exec(
			`INSERT IGNORE INTO notify_outbox (notify_key, notify_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
			 VALUES (?, ?, ?, 'pending', 0, '', ?, '', ?)`,
			notifyKey, notifyType, payload, nextRetryAt, now,
		); err2 != nil {
			return err2
		}
	}
	return nil
}

// ListRetry returns rows due for delivery (pending and next_retry_at <= now,
// ordered by id ascending, bounded).
func (m *NotifyOutboxModel) ListRetry(now string, limit int) ([]*NotifyOutboxRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := fmt.Sprintf(`SELECT %s FROM notify_outbox WHERE status = '%s' AND next_retry_at <= ? ORDER BY id ASC LIMIT %d`,
		notifyOutboxColumns, NotifyOutboxPending, limit)
	rows, err := m.db.Query(q, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*NotifyOutboxRow, 0, limit)
	for rows.Next() {
		var r NotifyOutboxRow
		if err := rows.Scan(scanNotifyOutbox(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkDelivered marks a successful delivery (idempotent: only transitions
// pending -> delivered).
func (m *NotifyOutboxModel) MarkDelivered(notifyKey, at string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET status = ?, delivered_at = ? WHERE notify_key = ? AND status = ?`,
		NotifyOutboxDelivered, at, notifyKey, NotifyOutboxPending,
	)
	return err
}

// MarkFailed records a failed retry attempt: attempts is overwritten and the
// next re-delivery time comes from the caller's backoff (Relay backs off
// exponentially by attempts).
func (m *NotifyOutboxModel) MarkFailed(notifyKey string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE notify_key = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, notifyKey, NotifyOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: set to dropped for the record
// (no more re-delivery, auditable).
func (m *NotifyOutboxModel) MarkDropped(notifyKey string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET status = ?, attempts = ?, last_error = ? WHERE notify_key = ?`,
		NotifyOutboxDropped, attempts, lastErr, notifyKey,
	)
	return err
}

// Prune removes rows in a terminal state: delivered by delivered_at, dropped
// by created_at (both deleted when earlier than before); returns rows deleted.
func (m *NotifyOutboxModel) Prune(before string) (int64, error) {
	res, err := m.db.Exec(
		`DELETE FROM notify_outbox WHERE (status = ? AND delivered_at <> '' AND delivered_at < ?) OR (status = ? AND created_at < ?)`,
		NotifyOutboxDelivered, before, NotifyOutboxDropped, before,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
