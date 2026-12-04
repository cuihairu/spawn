package model

import (
	"database/sql"
	"fmt"

	"github.com/tappi/tappi/services/community/internal/types"
)

// NotificationStore repository interface for in-app notifications (same
// dual-driver setup as CommentStore). Deduplication contract: UNIQUE
// (user_id, actor_id, type, target_id) + INSERT OR IGNORE, so one actor
// produces at most one notification per target action type (repeated likes
// do not flood the inbox).
// MarkRead has a 404-shaped path (not the recipient / missing row), with
// the ErrNotifNotFound sentinel.
type NotificationStore interface {
	CreateNotificationsTable() error
	Create(n *types.Notification) error
	ListByUser(userId, limit, offset int64) ([]*types.Notification, int64, error)
	CountUnread(userId int64) (int64, error)
	MarkAllRead(userId int64) error
	MarkRead(userId, id int64) error
}

type NotificationModel struct {
	db *sql.DB
}

// NewNotificationModel creates a notification model (connection pool clamped
// to 1, shared with the other models)
func NewNotificationModel(db *sql.DB) *NotificationModel {
	db.SetMaxOpenConns(1)
	return &NotificationModel{db: db}
}

const notificationColumns = `id, user_id, actor_id, actor_name, type, target_id, content, is_read, created_at`

func (m *NotificationModel) CreateNotificationsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS notifications (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			actor_id INTEGER NOT NULL DEFAULT 0,
			actor_name VARCHAR(64) NOT NULL DEFAULT '',
			type VARCHAR(32) NOT NULL,
			target_id INTEGER NOT NULL DEFAULT 0,
			content VARCHAR(256) NOT NULL DEFAULT '',
			is_read INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			UNIQUE (user_id, actor_id, type, target_id)
		)
	`
	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS notifications (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				user_id BIGINT NOT NULL,
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_name VARCHAR(64) NOT NULL DEFAULT '',
				type VARCHAR(32) NOT NULL,
				target_id BIGINT NOT NULL DEFAULT 0,
				content VARCHAR(256) NOT NULL DEFAULT '',
				is_read TINYINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_notif_dedup (user_id, actor_id, type, target_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create notifications table (tried SQLite and MySQL formats): %w", err)
		}
	}
	return nil
}

// Create idempotently inserts a notification: unique-key conflicts are
// silently ignored (SQLite INSERT OR IGNORE, falling back to INSERT IGNORE
// when the MySQL syntax fails, same strategy as like-relation inserts).
func (m *NotificationModel) Create(n *types.Notification) error {
	_, err := m.db.Exec(
		`INSERT OR IGNORE INTO notifications (user_id, actor_id, actor_name, type, target_id, content, is_read, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		n.UserId, n.ActorId, n.ActorName, n.Type, n.TargetId, n.Content, boolToInt(n.IsRead), n.CreatedAt,
	)
	if err == nil {
		return nil
	}
	if _, retryErr := m.db.Exec(
		`INSERT IGNORE INTO notifications (user_id, actor_id, actor_name, type, target_id, content, is_read, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		n.UserId, n.ActorId, n.ActorName, n.Type, n.TargetId, n.Content, boolToInt(n.IsRead), n.CreatedAt,
	); retryErr != nil {
		return fmt.Errorf("failed to write notification (SQLite: %v; MySQL: %w)", err, retryErr)
	}
	return nil
}

// ListByUser lists the recipient's notifications, id descending (newest
// first) plus the full total.
func (m *NotificationModel) ListByUser(userId, limit, offset int64) ([]*types.Notification, int64, error) {
	var total int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id = ?`, userId).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count notifications: %w", err)
	}

	rows, err := m.db.Query(
		`SELECT `+notificationColumns+` FROM notifications WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`,
		userId, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query notifications: %w", err)
	}
	defer rows.Close()

	list := make([]*types.Notification, 0)
	for rows.Next() {
		n := &types.Notification{}
		var isRead int64
		if err := rows.Scan(
			&n.Id, &n.UserId, &n.ActorId, &n.ActorName, &n.Type, &n.TargetId, &n.Content, &isRead, &n.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("failed to read notification: %w", err)
		}
		n.IsRead = isRead != 0
		list = append(list, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate notifications: %w", err)
	}
	return list, total, nil
}

func (m *NotificationModel) CountUnread(userId int64) (int64, error) {
	var count int64
	if err := m.db.QueryRow(
		`SELECT COUNT(*) FROM notifications WHERE user_id = ? AND is_read = 0`, userId,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("failed to count unread notifications: %w", err)
	}
	return count, nil
}

func (m *NotificationModel) MarkAllRead(userId int64) error {
	if _, err := m.db.Exec(`UPDATE notifications SET is_read = 1 WHERE user_id = ? AND is_read = 0`, userId); err != nil {
		return fmt.Errorf("failed to mark notification read: %w", err)
	}
	return nil
}

// MarkRead marks a single notification read: idempotent (re-marking an
// already-read row still succeeds -- MySQL's same-value update affects 0
// rows, so it falls back to a COUNT to tell the cases apart); a row that is
// not the recipient's or does not exist returns ErrNotifNotFound.
func (m *NotificationModel) MarkRead(userId, id int64) error {
	res, err := m.db.Exec(`UPDATE notifications SET is_read = 1 WHERE id = ? AND user_id = ?`, id, userId)
	if err != nil {
		return fmt.Errorf("failed to mark notification read: %w", err)
	}
	if n, rowErr := res.RowsAffected(); rowErr == nil && n == 0 {
		var one int
		if err := m.db.QueryRow(`SELECT COUNT(1) FROM notifications WHERE id = ? AND user_id = ?`, id, userId).Scan(&one); err != nil {
			return fmt.Errorf("failed to query notification: %w", err)
		}
		if one == 0 {
			return fmt.Errorf("failed to mark notification read: %w", ErrNotifNotFound)
		}
	}
	return nil
}
