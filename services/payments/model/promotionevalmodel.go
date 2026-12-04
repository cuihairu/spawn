package model

// GP-302 activity reward evaluation queue: enqueued after an order is PAID
// (order_id unique); the dispatcher pushes to promotions
// /internal/reward-evaluations (HMAC-signed S2S). At-least-once + consumer
// idempotency (promotions dedups uniquely by (order_id, activity_id));
// failures redeliver with exponential backoff (same as delivery ledger
// recovery; scanning resumes after a process restart).

import (
	"database/sql"
	"errors"
	"strings"
)

// Evaluation queue statuses.
const (
	EvalStatusPending = "pending"
	EvalStatusDone    = "done"
	EvalStatusFailed  = "failed"
)

// ErrEvalNotFound means the queue row does not exist.
var ErrEvalNotFound = errors.New("promotion evaluation not found")

// PromotionEval is an evaluation queue row (payload is the order fact JSON snapshot).
type PromotionEval struct {
	Id          int64  `json:"id"`
	OrderId     string `json:"order_id"`
	Channel     string `json:"channel"`
	Payload     string `json:"payload"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt string `json:"next_retry_at"`
	DoneAt      string `json:"done_at"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// PromotionEvalModel is the evaluation queue data access.
type PromotionEvalModel struct {
	db *sql.DB
}

// NewPromotionEvalModel constructs the model.
func NewPromotionEvalModel(db *sql.DB) *PromotionEvalModel {
	return &PromotionEvalModel{db: db}
}

// CreateTables creates the queue table (UNIQUE(order_id) = one evaluation
// event per order).
func (m *PromotionEvalModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS promotion_evaluations (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				order_id VARCHAR(64) NOT NULL,
				channel VARCHAR(32) NOT NULL DEFAULT '',
				payload TEXT NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'pending',
				attempts INTEGER NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL DEFAULT '',
				next_retry_at VARCHAR(48) NOT NULL DEFAULT '',
				done_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE (order_id)
			)`,
			`CREATE TABLE IF NOT EXISTS promotion_evaluations (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				order_id VARCHAR(64) NOT NULL,
				channel VARCHAR(32) NOT NULL DEFAULT '',
				payload TEXT NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'pending',
				attempts INT NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL,
				next_retry_at VARCHAR(48) NOT NULL DEFAULT '',
				done_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_eval_order (order_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create promotion evaluation queue table (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

// Enqueue enqueues a row (idempotent: an already-enqueued order is skipped).
func (m *PromotionEvalModel) Enqueue(orderID, channel, payload string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`INSERT INTO promotion_evaluations (order_id, channel, payload, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(order_id) DO NOTHING`,
		orderID, channel, payload, EvalStatusPending, now, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			_, err = m.db.Exec(
				`INSERT IGNORE INTO promotion_evaluations (order_id, channel, payload, status, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				orderID, channel, payload, EvalStatusPending, now, now,
			)
		}
	}
	return err
}

// ListRetry returns rows due for delivery (pending/failed and next_retry_at <=
// now, bounded).
func (m *PromotionEvalModel) ListRetry(now string, limit int) ([]*PromotionEval, error) {
	rows, err := m.db.Query(
		`SELECT id, order_id, channel, payload, status, attempts, last_error, next_retry_at, done_at, created_at, updated_at
		   FROM promotion_evaluations
		  WHERE status IN ('pending', 'failed') AND (next_retry_at = '' OR next_retry_at <= ?)
		  ORDER BY id ASC LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*PromotionEval
	for rows.Next() {
		var e PromotionEval
		if err := rows.Scan(&e.Id, &e.OrderId, &e.Channel, &e.Payload, &e.Status,
			&e.Attempts, &e.LastError, &e.NextRetryAt, &e.DoneAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &e)
	}
	return out, rows.Err()
}

// MarkDone records a successful delivery.
func (m *PromotionEvalModel) MarkDone(orderID string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`UPDATE promotion_evaluations SET status = 'done', done_at = ?, updated_at = ? WHERE order_id = ?`,
		now, now, orderID,
	)
	return err
}

// MarkFailed records a failure and sets the next retry time (exponential
// backoff, capped at 6x).
func (m *PromotionEvalModel) MarkFailed(orderID string, attempts int, cause string, next string) error {
	now := nowUTC()
	_, err := m.db.Exec(
		`UPDATE promotion_evaluations SET status = 'failed', attempts = ?, last_error = ?, next_retry_at = ?, updated_at = ? WHERE order_id = ?`,
		attempts, cause, next, now, orderID,
	)
	return err
}
