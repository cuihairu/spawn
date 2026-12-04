package model

import (
	"database/sql"
	"fmt"
	"time"
)

// FollowModel data access layer for follow relations (MySQL/SQLite dual
// driver, schema in CreateFollowsTable). A single table with a UNIQUE
// constraint on (user_id, target_type, target_id) expresses both relation
// kinds (user→topic / user→user).
// No in-process cache: relations are write-heavy, read-light lookups, and a
// single indexed query suffices; the bool return of Follow/Unfollow is
// decided by rows affected, matching the original in-memory store's set
// semantics. The connection pool is clamped to 1 (same single-instance
// assumption as TopicModel/PostModel).
type FollowModel struct {
	db *sql.DB
}

// FollowStore repository interface for follow relations: ServiceContext
// depends on the interface, and tests can inject failing implementations.
type FollowStore interface {
	FollowTopic(userId, topicId int64) bool
	UnfollowTopic(userId, topicId int64) bool
	ListFollowingTopicIds(userId int64) []int64
	ListFollowingUserIds(userId int64) []int64
	FollowUser(userId, targetUserId int64) bool
	UnfollowUser(userId, targetUserId int64) bool
}

var _ FollowStore = (*FollowModel)(nil)

// NewFollowModel creates a follow relation model (connection pool clamped to 1)
func NewFollowModel(db *sql.DB) *FollowModel {
	db.SetMaxOpenConns(1)
	return &FollowModel{db: db}
}

// CreateFollowsTable creates the follow relations table (used in
// development). It first tries the SQLite dialect and falls back to MySQL
// (same dual-format strategy as before); the unique index makes duplicate
// follow inserts conflict.
func (m *FollowModel) CreateFollowsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS follows (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			target_type VARCHAR(16) NOT NULL,
			target_id INTEGER NOT NULL,
			created_at VARCHAR(32) NOT NULL,
			UNIQUE (user_id, target_type, target_id)
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS follows (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				user_id BIGINT NOT NULL,
				target_type VARCHAR(16) NOT NULL,
				target_id BIGINT NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_follow (user_id, target_type, target_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create follows table (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// insertFollow inserts a relation; both dialects write idempotently (SQLite
// INSERT OR IGNORE / MySQL INSERT IGNORE), and a conflict (already followed)
// returns false.
func (m *FollowModel) insertFollow(userId int64, targetType string, targetId int64) bool {
	now := time.Now().UTC().Format(time.RFC3339)

	result, err := m.db.Exec(
		`INSERT OR IGNORE INTO follows (user_id, target_type, target_id, created_at) VALUES (?, ?, ?, ?)`,
		userId, targetType, targetId, now,
	)
	if err != nil {
		// SQLite dialect rejected (MySQL online): fall back to MySQL idempotent form
		result, err = m.db.Exec(
			`INSERT IGNORE INTO follows (user_id, target_type, target_id, created_at) VALUES (?, ?, ?, ?)`,
			userId, targetType, targetId, now,
		)
		if err != nil {
			return false
		}
	}

	n, err := result.RowsAffected()
	if err != nil {
		return false
	}
	return n == 1
}

// deleteFollow deletes a relation; no matching row (not followed) returns false.
func (m *FollowModel) deleteFollow(userId int64, targetType string, targetId int64) bool {
	result, err := m.db.Exec(
		`DELETE FROM follows WHERE user_id = ? AND target_type = ? AND target_id = ?`,
		userId, targetType, targetId,
	)
	if err != nil {
		return false
	}

	n, err := result.RowsAffected()
	if err != nil {
		return false
	}
	return n == 1
}

// FollowTopic follows a topic; a duplicate follow returns false (idempotent).
func (m *FollowModel) FollowTopic(userId, topicId int64) bool {
	return m.insertFollow(userId, "topic", topicId)
}

// UnfollowTopic unfollows a topic; returns false when no relation existed.
func (m *FollowModel) UnfollowTopic(userId, topicId int64) bool {
	return m.deleteFollow(userId, "topic", topicId)
}

// ListFollowingTopicIds lists the ids of topics a user follows, ascending
// (same order as the original in-memory store).
func (m *FollowModel) ListFollowingTopicIds(userId int64) []int64 {
	rows, err := m.db.Query(
		`SELECT target_id FROM follows WHERE user_id = ? AND target_type = 'topic' ORDER BY target_id`,
		userId,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}

// FollowUser follows a user; a duplicate follow returns false (idempotent).
func (m *FollowModel) FollowUser(userId, targetUserId int64) bool {
	return m.insertFollow(userId, "user", targetUserId)
}

// UnfollowUser unfollows a user; returns false when no relation existed.
func (m *FollowModel) UnfollowUser(userId, targetUserId int64) bool {
	return m.deleteFollow(userId, "user", targetUserId)
}

// ListFollowingUserIds lists the ids of users a user follows, ascending (M3
// follow feed: posts whose authors hit this set enter the feed; ordering
// matches ListFollowingTopicIds).
func (m *FollowModel) ListFollowingUserIds(userId int64) []int64 {
	rows, err := m.db.Query(
		`SELECT target_id FROM follows WHERE user_id = ? AND target_type = 'user' ORDER BY target_id`,
		userId,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}
