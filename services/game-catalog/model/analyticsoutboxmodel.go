package model

// GP-402 analytics fact-delivery outbox (local persistent compensation): when
// data-panel is briefly unreachable, download fact events are first written
// to this table (at-least-once) and redelivered by a scheduled Relay;
// ingestion on the data-panel side is idempotent via platform_events
// UNIQUE(event_id), so redelivery never double-counts facts. The outbox is
// only a delivery queue and takes no part in the main package-download flow.

import (
	"database/sql"
	"fmt"
)

// Delivery statuses: pending = awaiting delivery / delivered = delivered /
// dropped = dropped after retries exhausted (kept as an auditable record,
// never permanently occupies the queue).
const (
	AnalyticsOutboxPending   = "pending"
	AnalyticsOutboxDelivered = "delivered"
	AnalyticsOutboxDropped   = "dropped"
)

// AnalyticsOutboxRow is a single pending/delivered fact event (payload is the
// {"events":[Event]} JSON as-is; the Relay redelivers it item by item).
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

// AnalyticsOutboxModel is the data access layer for the fact-event outbox.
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

// Enqueue enqueues a fact event (idempotent: event_id is unique; duplicate
// enqueues are ignored and do not reset the existing failure backoff/attempt
// count). nextRetryAt is the earliest redelivery time after the first
// synchronous delivery attempt fails.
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

// ListRetry returns due pending rows (pending with next_retry_at <= now,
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

// MarkDelivered records a successful delivery (idempotent: only the
// pending → delivered transition).
func (m *AnalyticsOutboxModel) MarkDelivered(eventId, at string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, delivered_at = ? WHERE event_id = ? AND status = ?`,
		AnalyticsOutboxDelivered, at, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkFailed records one failed retry: attempts is overwritten and the next
// redelivery is scheduled at the caller-provided backoff time (the Relay
// applies exponential backoff based on attempts).
func (m *AnalyticsOutboxModel) MarkFailed(eventId string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE event_id = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, eventId, AnalyticsOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: sets dropped to keep an audit trail
// (no further redelivery, still visible to audits).
func (m *AnalyticsOutboxModel) MarkDropped(eventId string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE analytics_outbox SET status = ?, attempts = ?, last_error = ? WHERE event_id = ?`,
		AnalyticsOutboxDropped, attempts, lastErr, eventId,
	)
	return err
}

// Prune removes terminal-state rows: delivered by delivered_at, dropped by
// created_at (both deleted when earlier than before); returns the number of
// deleted rows.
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

// nowUTC is provided by adminmodel.go (same package, same form: RFC3339 UTC).
