package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/tappi/tappi/services/content-service/internal/cache"
)

var ErrCommentNotFound = errors.New("comment not found")

type Comment struct {
	Id         int64  `json:"id"`
	TargetType string `json:"target_type"` // "guide", "game", etc.
	TargetId   int64  `json:"target_id"`
	UserId     int64  `json:"user_id"`
	UserName   string `json:"user_name"`
	Content    string `json:"content"`
	ParentId   int64  `json:"parent_id,omitempty"`
	ReplyToId  int64  `json:"reply_to_id,omitempty"`
	Likes      int    `json:"likes"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type CommentFilter struct {
	TargetType string
	TargetId   int64
	Page       int
	PageSize   int
}

// Cache params: in-process TTL+LRU (design rationale in docs/development-guide.md,
// "Database Integration -> Design Decisions"). The 60s TTL also backstops eventual
// consistency for any missed invalidation.
const (
	defaultCommentCacheTTL = 60 * time.Second
	defaultCommentCacheMax = 4096
)

// CommentModel comment data access layer (dual MySQL/SQLite driver; schema in
// CreateCommentsTable). Get reads the in-process cache; Create/Delete/Like go
// through unified invalidation; no negative caching. List reads all rows then
// filters in the app layer; pool clamped to 1 (single instance + SQLite
// multi-connection isolation, same as GuideModel).
type CommentModel struct {
	db    *sql.DB
	cache *cache.Cache[string, Comment]
}

// CommentStore comment repository interface: ServiceContext depends on the
// interface so tests can inject fault implementations.
type CommentStore interface {
	List(filter CommentFilter) ([]*Comment, int)
	Get(id int64) (*Comment, error)
	Create(comment *Comment) (*Comment, error)
	Delete(id int64) error
	Like(id int64) (int, error)
}

var _ CommentStore = (*CommentModel)(nil)

// NewCommentModel creates the comment model (cache on by default; pool clamped to 1)
func NewCommentModel(db *sql.DB) *CommentModel {
	db.SetMaxOpenConns(1)
	return &CommentModel{
		db:    db,
		cache: cache.New[string, Comment](defaultCommentCacheTTL, defaultCommentCacheMax),
	}
}

const commentColumns = "id, target_type, target_id, user_id, user_name, content, parent_id, reply_to_id, likes, created_at, updated_at"

// CreateCommentsTable creates the comments table (for development). Tries the
// SQLite dialect first, falls back to MySQL on failure (same dual-format
// strategy as user-service.CreateUsersTable).
func (m *CommentModel) CreateCommentsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS comments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			target_type VARCHAR(32) NOT NULL,
			target_id INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL DEFAULT 0,
			user_name VARCHAR(64) NOT NULL,
			content TEXT NOT NULL,
			parent_id INTEGER NOT NULL DEFAULT 0,
			reply_to_id INTEGER NOT NULL DEFAULT 0,
			likes INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS comments (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				target_type VARCHAR(32) NOT NULL,
				target_id BIGINT NOT NULL DEFAULT 0,
				user_id BIGINT NOT NULL DEFAULT 0,
				user_name VARCHAR(64) NOT NULL,
				content TEXT NOT NULL,
				parent_id BIGINT NOT NULL DEFAULT 0,
				reply_to_id BIGINT NOT NULL DEFAULT 0,
				likes INT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("create comments table failed (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// Seed inserts comments from the given entries (explicitly preserving id,
// skipping nil and non-positive ids), for embedded seed init and test loading.
func (m *CommentModel) Seed(comments []*Comment) error {
	for _, comment := range comments {
		if comment == nil || comment.Id <= 0 {
			continue
		}
		if err := m.insertRow(comment); err != nil {
			return err
		}
	}
	return nil
}

// SeedIfEmpty writes embedded seed data when the table is empty (demo content
// on first startup).
func (m *CommentModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM comments`).Scan(&count); err != nil {
		return fmt.Errorf("count comments failed: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedComments())
}

func (m *CommentModel) insertRow(comment *Comment) error {
	// Seed preserves id explicitly (autoincrement continues after the max id),
	// matching the original in-memory repo load semantics
	_, err := m.db.Exec(
		`INSERT INTO comments (`+commentColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		comment.Id, comment.TargetType, comment.TargetId, comment.UserId, comment.UserName,
		comment.Content, comment.ParentId, comment.ReplyToId,
		comment.Likes, comment.CreatedAt, comment.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert comment failed: %w", err)
	}
	return nil
}

func commentKey(id int64) string { return "id:" + strconv.FormatInt(id, 10) }

// getFromDB queries the DB directly, bypassing the cache (write paths must
// use persisted truth).
func (m *CommentModel) getFromDB(id int64) (*Comment, error) {
	comment := &Comment{}
	err := m.db.QueryRow(`SELECT `+commentColumns+` FROM comments WHERE id = ?`, id).
		Scan(&comment.Id, &comment.TargetType, &comment.TargetId, &comment.UserId,
			&comment.UserName, &comment.Content, &comment.ParentId, &comment.ReplyToId,
			&comment.Likes, &comment.CreatedAt, &comment.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, ErrCommentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query comment failed: %w", err)
	}
	return comment, nil
}

// Get finds a comment by id (cache-first). Returns the ErrCommentNotFound
// sentinel on miss.
func (m *CommentModel) Get(id int64) (*Comment, error) {
	key := commentKey(id)
	if cached, ok := m.cache.Get(key); ok {
		return &cached, nil
	}

	comment, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Set(key, *comment)
	return comment, nil
}

// Create makes a new comment: resets likes, writes RFC3339 timestamps,
// inserts with an autoincrement PK, and invalidates the new row's cache key
// (no negative cache, usually nothing to delete; guards the same-id rebuild
// path).
func (m *CommentModel) Create(comment *Comment) (*Comment, error) {
	if comment == nil {
		return nil, errors.New("comment payload required")
	}

	now := time.Now().Format(time.RFC3339)
	comment.Id = 0
	comment.CreatedAt = now
	comment.UpdatedAt = now
	comment.Likes = 0

	result, err := m.db.Exec(
		// Create does not write id: autoincrement PK, retrieved via LastInsertId
		// (the id column is only explicitly set by Seed)
		`INSERT INTO comments (target_type, target_id, user_id, user_name, content,
			parent_id, reply_to_id, likes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		comment.TargetType, comment.TargetId, comment.UserId, comment.UserName,
		comment.Content, comment.ParentId, comment.ReplyToId,
		comment.Likes, comment.CreatedAt, comment.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert comment failed: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("get comment id failed: %w", err)
	}
	comment.Id = id

	m.cache.Delete(commentKey(id))
	return comment, nil
}

// Delete removes a comment; autoincrement PKs never reuse deleted ids (matching
// the original in-memory repo).
func (m *CommentModel) Delete(id int64) error {
	result, err := m.db.Exec(`DELETE FROM comments WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete comment failed: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("confirm comment exists failed: %w", err)
	} else if n == 0 {
		return ErrCommentNotFound
	}

	m.cache.Delete(commentKey(id))
	return nil
}

// Like likes a comment and returns the latest count.
func (m *CommentModel) Like(id int64) (int, error) {
	result, err := m.db.Exec(`UPDATE comments SET likes = likes + 1 WHERE id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("like comment failed: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, fmt.Errorf("confirm comment exists failed: %w", err)
	} else if n == 0 {
		return 0, ErrCommentNotFound
	}

	var likes int
	if err := m.db.QueryRow(`SELECT likes FROM comments WHERE id = ?`, id).Scan(&likes); err != nil {
		return 0, fmt.Errorf("query comment likes failed: %w", err)
	}

	m.cache.Delete(commentKey(id))
	return likes, nil
}

// all reads all comments ordered by id ascending — the original in-memory
// repo used insertion order; autoincrement ids are monotonic so id order
// strictly equals insertion order, zero semantic drift.
func (m *CommentModel) all() ([]*Comment, error) {
	rows, err := m.db.Query(`SELECT ` + commentColumns + ` FROM comments ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query comment list failed: %w", err)
	}
	defer rows.Close()

	var comments []*Comment
	for rows.Next() {
		comment := &Comment{}
		if err := rows.Scan(&comment.Id, &comment.TargetType, &comment.TargetId,
			&comment.UserId, &comment.UserName, &comment.Content, &comment.ParentId,
			&comment.ReplyToId, &comment.Likes, &comment.CreatedAt, &comment.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan comment row failed: %w", err)
		}
		comments = append(comments, comment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate comment rows failed: %w", err)
	}
	return comments, nil
}

// List lists comments by filter (in-app filtering + pagination clamping,
// invalid page/size degrade safely).
func (m *CommentModel) List(filter CommentFilter) ([]*Comment, int) {
	comments, err := m.all()
	if err != nil {
		return nil, 0
	}

	var filtered []*Comment
	for _, comment := range comments {
		if comment == nil {
			continue
		}
		if !matchesComment(comment, filter) {
			continue
		}
		filtered = append(filtered, comment)
	}

	total := len(filtered)
	start := (filter.Page - 1) * filter.PageSize
	// invalid paging params (page<1 or size<0) clamp to an empty page/first
	// page, avoiding a negative-index slice panic
	if start < 0 {
		start = 0
	}
	end := start + filter.PageSize
	if end < start {
		end = start
	}

	if start > total {
		start = total
	}
	if end > total {
		end = total
	}

	result := make([]*Comment, end-start)
	copy(result, filtered[start:end])

	return result, total
}

func matchesComment(comment *Comment, filter CommentFilter) bool {
	if filter.TargetType != "" && comment.TargetType != filter.TargetType {
		return false
	}

	if filter.TargetId > 0 && comment.TargetId != filter.TargetId {
		return false
	}

	return true
}

func defaultSeedComments() []*Comment {
	return []*Comment{
		{
			Id:         1,
			TargetType: "guide",
			TargetId:   1,
			UserId:     2001,
			UserName:   "玩家A",              // i18n-keep
			Content:    "这个攻略写得太好了！帮了我大忙！", // i18n-keep
			Likes:      15,
			CreatedAt:  "2024-01-16T08:30:00Z",
			UpdatedAt:  "2024-01-16T08:30:00Z",
		},
		{
			Id:         2,
			TargetType: "guide",
			TargetId:   1,
			UserId:     2002,
			UserName:   "游戏爱好者",            // i18n-keep
			Content:    "前期确实按照这个思路打会轻松很多", // i18n-keep
			Likes:      8,
			CreatedAt:  "2024-01-17T10:15:00Z",
			UpdatedAt:  "2024-01-17T10:15:00Z",
		},
		{
			Id:         3,
			TargetType: "guide",
			TargetId:   2,
			UserId:     2003,
			UserName:   "射击之王",              // i18n-keep
			Content:    "这些训练方法确实有效，枪法进步明显", // i18n-keep
			ParentId:   0,
			Likes:      23,
			CreatedAt:  "2024-01-19T14:20:00Z",
			UpdatedAt:  "2024-01-19T14:20:00Z",
		},
	}
}
