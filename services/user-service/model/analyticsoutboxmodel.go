package model

// GP-402 analytics fact delivery outbox (locally persisted compensation):
// when data-panel is briefly unreachable, register/login fact events are first
// persisted to this table (at-least-once) and re-delivered by a scheduled
// Relay; the data-panel side platform_events UNIQUE(event_id) makes intake
// idempotent, so re-delivery never double-counts facts. The outbox is only a
// delivery queue and does not participate in the register/login path.

import (
	"database/sql"
	"fmt"
	"time"
)

// Delivery status: pending = waiting for delivery / delivered = delivered /
// dropped = discarded after exhausting retries (kept as an auditable trace
// rather than held forever by the queue).
const (
	AnalyticsOutboxPending   = "pending"
	AnalyticsOutboxDelivered = "delivered"
	AnalyticsOutboxDropped   = "dropped"
)

// AnalyticsOutboxRow is a single pending/delivered fact event (the payload is
// the raw {"events":[Event]} JSON, re-delivered verbatim by the Relay).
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

// AnalyticsOutboxModel is the data access for the fact event outbox.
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
		return fmt.Errorf("failed to create analytics outbox table (tried SQLite and MySQL formats): %v", err2)
	}
	return nil
}

// Enqueue appends a fact event to the outbox (idempotent: event_id is unique,
// so repeated enqueues are ignored and never reset the existing backoff /
// attempt count). nextRetryAt is the earliest possible re-delivery time after
// a failed synchronous first attempt.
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

// ListRetry lists rows due for delivery (pending and next_retry_at <= now,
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

// MarkDelivered marks delivery successful (idempotent: only pending → delivered).
func (m *AnalyticsOutboxModel) MarkDelivered(eventId, at string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, delivered_at = ? WHERE event_id = ? AND status = ?`,
		AnalyticsOutboxDelivered, at, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkFailed records a failed retry: attempts is overwritten and the next
// re-delivery time is taken from the caller-provided backoff (the Relay
// applies exponential backoff by attempts).
func (m *AnalyticsOutboxModel) MarkFailed(eventId string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE event_id = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: status set to dropped, kept as an
// auditable trace (no further re-delivery, still queryable).
func (m *AnalyticsOutboxModel) MarkDropped(eventId string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, attempts = ?, last_error = ? WHERE event_id = ?`,
		AnalyticsOutboxDropped, attempts, lastErr, eventId,
	)
	return err
}

// Prune removes terminal rows: delivered ones by delivered_at, dropped ones by
// created_at (both deleted when older than before), returning the row count.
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

// nowUTC returns the current UTC time (RFC3339, the uniform shape for outbox
// time fields).
func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}
