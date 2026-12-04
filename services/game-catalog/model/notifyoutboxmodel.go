package model

// GP-306/401 business-notification delivery outbox (local persistent
// compensation): when community is briefly unreachable, server-open
// reminders/version notices/launch notices etc. are first written to this
// table (at-least-once) and redelivered by a scheduled Relay. Redelivery
// safety is guaranteed by UNIQUE(user_id, actor_id, type, target_id) on the
// community-side notifications table — replaying the same batch is silently
// ignored by INSERT OR IGNORE for users already written, so only missing
// users are delivered and no duplicate in-app messages are produced. The
// outbox is only a delivery queue and takes no part in the server
// open/listing/moderation-disposition main flows.

import (
	"database/sql"
	"fmt"
)

// Delivery statuses: pending = awaiting delivery / delivered = delivered /
// dropped = dropped after retries exhausted (kept as an auditable record,
// never permanently occupies the queue).
const (
	NotifyOutboxPending   = "pending"
	NotifyOutboxDelivered = "delivered"
	NotifyOutboxDropped   = "dropped"
)

// NotifyOutboxRow is a single pending/delivered business notification
// (payload is the Notification JSON as-is; the Relay redelivers it item by
// item).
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

// NotifyOutboxModel is the data access layer for the business-notification
// outbox.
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

// Enqueue enqueues a notification (idempotent: notify_key is unique;
// duplicate enqueues are ignored and do not reset the existing failure
// backoff/attempt count). nextRetryAt is the earliest redelivery time after
// the first synchronous delivery attempt fails.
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

// ListRetry returns due pending rows (pending with next_retry_at <= now,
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

// MarkDelivered records a successful delivery (idempotent: only the
// pending → delivered transition).
func (m *NotifyOutboxModel) MarkDelivered(notifyKey, at string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET status = ?, delivered_at = ? WHERE notify_key = ? AND status = ?`,
		NotifyOutboxDelivered, at, notifyKey, NotifyOutboxPending,
	)
	return err
}

// MarkFailed records one failed retry: attempts is overwritten and the next
// redelivery is scheduled at the caller-provided backoff time (the Relay
// applies exponential backoff based on attempts).
func (m *NotifyOutboxModel) MarkFailed(notifyKey string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE notify_key = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, notifyKey, NotifyOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: sets dropped to keep an audit trail
// (no further redelivery, still visible to audits).
func (m *NotifyOutboxModel) MarkDropped(notifyKey string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE notify_outbox SET status = ?, attempts = ?, last_error = ? WHERE notify_key = ?`,
		NotifyOutboxDropped, attempts, lastErr, notifyKey,
	)
	return err
}

// Prune removes terminal-state rows: delivered by delivered_at, dropped by
// created_at (both deleted when earlier than before); returns the number of
// deleted rows.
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
