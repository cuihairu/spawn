package model

// GP-403 promo attribution outbox (locally persisted compensation): when a
// registration carries a click_id, the promo channel is resolved against
// game-catalog. Resolution used to be a synchronous HTTP call, so a brief
// game-catalog outage lost the attribution (registration itself was
// unaffected, but the channel never got credit for that signup). The
// attribution intent is first persisted to this table; on resolution failure
// the row stays pending and is re-delivered by a scheduled Relay. The
// game-catalog side computes attribution from the request's registered_at and
// writes user_id back idempotently (one attribution per click), so
// re-delivery neither duplicates nor mis-attributes.

import (
	"database/sql"
	"fmt"
)

// Delivery status: pending = waiting for resolution / delivered = resolved /
// dropped = discarded after exhausting retries (kept as an auditable trace
// rather than held forever by the queue).
const (
	PromoAttrOutboxPending   = "pending"
	PromoAttrOutboxDelivered = "delivered"
	PromoAttrOutboxDropped   = "dropped"
)

// PromoAttrOutboxRow is a single attribution intent (the payload is the
// resolve request body JSON, re-delivered verbatim by the Relay).
type PromoAttrOutboxRow struct {
	Id           int64  `json:"id"`
	AttrKey      string `json:"attr_key"`
	ClickId      string `json:"click_id"`
	UserId       int64  `json:"user_id"`
	RegisteredAt string `json:"registered_at"`
	Payload      string `json:"payload"`
	Status       string `json:"status"`
	Attempts     int    `json:"attempts"`
	LastError    string `json:"last_error"`
	NextRetryAt  string `json:"next_retry_at"`
	DeliveredAt  string `json:"delivered_at"`
	CreatedAt    string `json:"created_at"`
}

const promoAttrOutboxColumns = "id, attr_key, click_id, user_id, registered_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at"

func scanPromoAttrOutbox(r *PromoAttrOutboxRow) []any {
	return []any{&r.Id, &r.AttrKey, &r.ClickId, &r.UserId, &r.RegisteredAt, &r.Payload,
		&r.Status, &r.Attempts, &r.LastError, &r.NextRetryAt, &r.DeliveredAt, &r.CreatedAt}
}

// PromoAttrOutboxModel is the data access for the attribution intent outbox.
type PromoAttrOutboxModel struct {
	db *sql.DB
}

func NewPromoAttrOutboxModel(db *sql.DB) *PromoAttrOutboxModel {
	return &PromoAttrOutboxModel{db: db}
}

func (m *PromoAttrOutboxModel) CreateTables() error {
	_, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS promo_attribution_outbox (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		attr_key VARCHAR(128) NOT NULL UNIQUE,
		click_id VARCHAR(64) NOT NULL,
		user_id INTEGER NOT NULL DEFAULT 0,
		registered_at VARCHAR(32) NOT NULL DEFAULT '',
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
	_, err2 := m.db.Exec(`CREATE TABLE IF NOT EXISTS promo_attribution_outbox (
		id BIGINT PRIMARY KEY AUTO_INCREMENT,
		attr_key VARCHAR(128) NOT NULL UNIQUE,
		click_id VARCHAR(64) NOT NULL,
		user_id BIGINT NOT NULL DEFAULT 0,
		registered_at VARCHAR(32) NOT NULL DEFAULT '',
		payload TEXT NOT NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'pending',
		attempts INT NOT NULL DEFAULT 0,
		last_error VARCHAR(512) NOT NULL DEFAULT '',
		next_retry_at VARCHAR(40) NOT NULL DEFAULT '',
		delivered_at VARCHAR(32) NOT NULL DEFAULT '',
		created_at VARCHAR(32) NOT NULL,
		KEY idx_promo_attr_outbox_retry (status, next_retry_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err2 != nil {
		return fmt.Errorf("failed to create promo attribution outbox table (tried SQLite and MySQL formats): %v", err2)
	}
	return nil
}

// Enqueue appends an attribution intent (idempotent: attr_key is unique, so
// repeated enqueues are ignored and never reset the existing backoff / attempt
// count). nextRetryAt is the earliest possible re-delivery time after a failed
// synchronous first attempt. nowUTC is provided by analyticsoutboxmodel.go
// (same package, same shape).
func (m *PromoAttrOutboxModel) Enqueue(attrKey, clickId string, userId int64, registeredAt, payload, nextRetryAt string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO promo_attribution_outbox (attr_key, click_id, user_id, registered_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
		 VALUES (?, ?, ?, ?, ?, 'pending', 0, '', ?, '', ?)`,
		attrKey, clickId, userId, registeredAt, payload, nextRetryAt, now,
	)
	if err != nil {
		if _, err2 := m.db.Exec(
			`INSERT IGNORE INTO promo_attribution_outbox (attr_key, click_id, user_id, registered_at, payload, status, attempts, last_error, next_retry_at, delivered_at, created_at)
			 VALUES (?, ?, ?, ?, ?, 'pending', 0, '', ?, '', ?)`,
			attrKey, clickId, userId, registeredAt, payload, nextRetryAt, now,
		); err2 != nil {
			return err2
		}
	}
	return nil
}

// ListRetry lists rows due for resolution (pending and next_retry_at <= now,
// ordered by id ascending, bounded).
func (m *PromoAttrOutboxModel) ListRetry(now string, limit int) ([]*PromoAttrOutboxRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := fmt.Sprintf(`SELECT %s FROM promo_attribution_outbox WHERE status = '%s' AND next_retry_at <= ? ORDER BY id ASC LIMIT %d`,
		promoAttrOutboxColumns, PromoAttrOutboxPending, limit)
	rows, err := m.db.Query(q, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*PromoAttrOutboxRow, 0, limit)
	for rows.Next() {
		var r PromoAttrOutboxRow
		if err := rows.Scan(scanPromoAttrOutbox(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkDelivered marks resolution accepted (idempotent: only pending → delivered).
func (m *PromoAttrOutboxModel) MarkDelivered(attrKey, at string) error {
	_, err := m.db.Exec(
		`UPDATE promo_attribution_outbox SET status = ?, delivered_at = ? WHERE attr_key = ? AND status = ?`,
		PromoAttrOutboxDelivered, at, attrKey, PromoAttrOutboxPending,
	)
	return err
}

// MarkFailed records a failed re-delivery: attempts is overwritten and the
// next re-delivery time is taken from the caller-provided backoff (the Relay
// applies exponential backoff by attempts).
func (m *PromoAttrOutboxModel) MarkFailed(attrKey string, attempts int, lastErr, nextRetryAt string) error {
	_, err := m.db.Exec(
		`UPDATE promo_attribution_outbox SET attempts = ?, last_error = ?, next_retry_at = ? WHERE attr_key = ? AND status = ?`,
		attempts, lastErr, nextRetryAt, attrKey, PromoAttrOutboxPending,
	)
	return err
}

// MarkDropped marks retries exhausted: status set to dropped, kept as an
// auditable trace (no further re-delivery, still queryable).
func (m *PromoAttrOutboxModel) MarkDropped(attrKey string, attempts int, lastErr string) error {
	_, err := m.db.Exec(
		`UPDATE promo_attribution_outbox SET status = ?, attempts = ?, last_error = ? WHERE attr_key = ?`,
		PromoAttrOutboxDropped, attempts, lastErr, attrKey,
	)
	return err
}

// Prune removes terminal rows: delivered ones by delivered_at, dropped ones by
// created_at (both deleted when older than before), returning the row count.
func (m *PromoAttrOutboxModel) Prune(before string) (int64, error) {
	res, err := m.db.Exec(
		`DELETE FROM promo_attribution_outbox WHERE (status = ? AND delivered_at <> '' AND delivered_at < ?) OR (status = ? AND created_at < ?)`,
		PromoAttrOutboxDelivered, before, PromoAttrOutboxDropped, before,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
