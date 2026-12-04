package model

// GP-402 analytics fact delivery outbox (local persistent compensation): when
// data-panel is briefly unreachable, order_paid / refund_requested fact
// events are first persisted to this table (at-least-once) and re-delivered
// by a scheduled Relay; data-panel ingests idempotently via platform_events
// UNIQUE(event_id), so re-delivery does not double-count facts. Event facts
// are assembled on the payments side (clients must not report amounts); the
// outbox is only a delivery queue and takes no part in the payment main flow.

import (
	"database/sql"
	"fmt"
)

// Delivery status: pending = awaiting delivery / delivered = sent /
// dropped = retries exhausted and discarded (kept as an audit trail, does not
// occupy the queue forever).
const (
	AnalyticsOutboxPending   = "pending"
	AnalyticsOutboxDelivered = "delivered"
	AnalyticsOutboxDropped   = "dropped"
)

// AnalyticsOutboxRow is a single pending/delivered fact event (payload is the
// raw {"events":[Event]} JSON; Relay re-delivers them one by one).
type AnalyticsOutboxRow struct {
	Id          int64  `json:"id"`
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	Payload     string `json:"payload"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt string `json:"next_retry_at"`
	DeliveredAt string `json:"delivered_at"`
	CreatedAt   string `json:"created_at"`
}

const analyticsOutboxColumns = "id, event_id, event_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at"

func scanAnalyticsOutbox(r *AnalyticsOutboxRow) []any {
	return []any{&r.Id, &r.EventId, &r.EventType, &r.Payload, &r.Status, &r.Attempts,
		&r.LastError, &r.NextRetryAt, &r.DeliveredAt, &r.CreatedAt}
}

// AnalyticsOutboxModel is the fact event outbox data access.
type AnalyticsOutboxModel struct {
	db *sql.DB
}

func NewAnalyticsOutboxModel(db *sql.DB) *AnalyticsOutboxModel {
	return &AnalyticsOutboxModel{db: db}
}

func (m *AnalyticsOutboxModel) CreateTables() error {
	_, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS analytics_outbox (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event_id VARCHAR(64) NOT NULL UNIQUE,
		event_type VARCHAR(32) NOT NULL,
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
	_, err2 := m.db.Exec(`CREATE TABLE IF NOT EXISTS analytics_outbox (
		id BIGINT PRIMARY KEY AUTO_INCREMENT,
		event_id VARCHAR(64) NOT NULL UNIQUE,
		event_type VARCHAR(32) NOT NULL,
		payload TEXT NOT NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts INT NOT NULL DEFAULT 0,
		last_error VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at VARCHAR(32) NOT NULL DEFAULT '',
		created_at VARCHAR(32) NOT NULL,
		KEY idx_analytics_outbox_retry (status, next_retry_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err2 != nil {
		return fmt.Errorf("failed to create analytics outbox table (tried both SQLite and MySQL forms): %v", err2)
	}
	return nil
}

// Enqueue queues a fact event (idempotent: event_id is unique; duplicate
// enqueues are ignored and do not reset existing failure backoff/attempt
// counts). nextRetryAt is the earliest re-delivery time after the synchronous
// first delivery attempt fails.
func (m *AnalyticsOutboxModel) Enqueue(eventId, eventType, payload, nextRetryAt string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO analytics_outbox (event_id, event_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
		 VALUES (?, ?, ?, 'pending', 0, '', ?, '', ?)`,
		eventId, eventType, payload, nextRetryAt, now,
	)
	if err != nil {
		if _, err2 := m.db.Exec(
			`INSERT IGNORE INTO analytics_outbox (event_id, event_type, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
			 VALUES (?, ?, ?, 'pending', 0, '', ?, '', ?)`,
			eventId, eventType, payload, nextRetryAt, now,
		); err2 != nil {
			return err2
		}
	}
	return nil
}

// ListRetry returns rows due for delivery (pending and next_retry_at <= now,
// ordered by id ascending, bounded).
func (m *AnalyticsOutboxModel) ListRetry(now string, limit int) ([]*AnalyticsOutboxRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := fmt.Sprintf(`SELECT %s FROM analytics_outbox WHERE status = '%s' AND next_retry_at <= ? ORDER BY id ASC LIMIT %d`,
		analyticsOutboxColumns, AnalyticsOutboxPending, limit)
	rows, err := m.db.Query(q, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*AnalyticsOutboxRow, 0, limit)
	for rows.Next() {
		var r AnalyticsOutboxRow
		if err := rows.Scan(scanAnalyticsOutbox(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkDelivered marks a successful delivery (idempotent: only transitions
// pending -> delivered).
func (m *AnalyticsOutboxModel) MarkDelivered(eventId, at string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, delivered_at = ? WHERE event_id = ? AND status = ?`,
		AnalyticsOutboxDelivered, at, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkFailed records a failed retry attempt: attempts is overwritten and the
// next re-delivery time comes from the caller's backoff (Relay backs off
// exponentially by attempts).
func (m *AnalyticsOutboxModel) MarkFailed(eventId string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE event_id = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: set to dropped for the record
// (no more re-delivery, auditable).
func (m *AnalyticsOutboxModel) MarkDropped(eventId string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, attempts = ?, last_error = ? WHERE event_id = ?`,
		AnalyticsOutboxDropped, attempts, lastErr, eventId,
	)
	return err
}

// Prune removes rows in a terminal state: delivered by delivered_at, dropped
// by created_at (both deleted when earlier than before); returns rows deleted.
func (m *AnalyticsOutboxModel) Prune(before string) (int64, error) {
	res, err := m.db.Exec(
		`DELETE FROM analytics_outbox WHERE (status = ? AND delivered_at <> '' AND delivered_at < ?) OR (status = ? AND created_at < ?)`,
		AnalyticsOutboxDelivered, before, AnalyticsOutboxDropped, before,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
