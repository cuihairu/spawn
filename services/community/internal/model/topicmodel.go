package model

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/community/internal/cache"
	"github.com/tappi/tappi/services/community/internal/types"
)

// Cache parameters: in-process TTL+LRU (design decision in
// docs/development-guide.md, "Database integration → Design decisions").
// The 60s TTL also backstops any eventual-consistency misses in invalidation.
const (
	defaultTopicCacheTTL = 60 * time.Second
	defaultTopicCacheMax = 4096
)

// TopicModel data access layer for topics (MySQL/SQLite dual driver,
// schema in CreateTopicsTable). Get reads the in-process cache;
// Create/IncrementXxx go through the unified invalidation point; no
// negative caching.
// List does an application-side filter after reading everything -- topics
// are a few dozen rows, and the case-insensitive keyword match plus the
// pagination-clamping semantics must match the original file store, so
// nothing is pushed down to SQL.
// Single-instance deployment with SQLite file/in-memory DB multi-connection
// isolation: the connection pool is clamped to 1, serializing database
// access (write rate is low, not a bottleneck).
type TopicModel struct {
	db    *sql.DB
	cache *cache.Cache[string, types.Topic]
}

// TopicStore repository interface for topics: ServiceContext depends on the
// interface, and tests can inject failing implementations.
type TopicStore interface {
	Get(id int64) (*types.Topic, error)
	Create(req *types.CreateTopicReq) (*types.Topic, error)
	List(keyword string, isOfficial bool, limit, offset int64) ([]types.Topic, int64)
	IncrementPostCount(topicId, delta int64) error
	IncrementFollowerCount(topicId, delta int64) error
}

var _ TopicStore = (*TopicModel)(nil)

// NewTopicModel creates a topic model (cache enabled by default; connection
// pool clamped to 1)
func NewTopicModel(db *sql.DB) *TopicModel {
	db.SetMaxOpenConns(1)
	return &TopicModel{
		db:    db,
		cache: cache.New[string, types.Topic](defaultTopicCacheTTL, defaultTopicCacheMax),
	}
}

const topicColumns = "id, name, description, icon, cover_image, is_official, post_count, follower_count, created_at, updated_at"

// CreateTopicsTable creates the topics table (used in development). It first
// tries the SQLite dialect and falls back to MySQL (same dual-format strategy
// as user-service.CreateUsersTable).
func (m *TopicModel) CreateTopicsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS topics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name VARCHAR(128) NOT NULL,
			description VARCHAR(1024) NOT NULL DEFAULT '',
			icon VARCHAR(512) NOT NULL DEFAULT '',
			cover_image VARCHAR(512) NOT NULL DEFAULT '',
			is_official INTEGER NOT NULL DEFAULT 0,
			post_count INTEGER NOT NULL DEFAULT 0,
			follower_count INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS topics (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				name VARCHAR(128) NOT NULL,
				description VARCHAR(1024) NOT NULL DEFAULT '',
				icon VARCHAR(512) NOT NULL DEFAULT '',
				cover_image VARCHAR(512) NOT NULL DEFAULT '',
				is_official TINYINT NOT NULL DEFAULT 0,
				post_count INT NOT NULL DEFAULT 0,
				follower_count INT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create topics table (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// Seed writes topics from the given entries (explicitly preserving ids,
// skipping nil and non-positive ids), for embedded seed initialization and
// test loading.
func (m *TopicModel) Seed(topics []*types.Topic) error {
	for _, topic := range topics {
		if topic == nil || topic.Id <= 0 {
			continue
		}
		if _, err := m.db.Exec(
			`INSERT INTO topics (`+topicColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			topic.Id, topic.Name, topic.Description, topic.Icon, topic.CoverImage,
			boolToInt(topic.IsOfficial), topic.PostCount, topic.FollowerCount,
			topic.CreatedAt, topic.UpdatedAt,
		); err != nil {
			return fmt.Errorf("failed to write topic: %w", err)
		}
	}
	return nil
}

// SeedIfEmpty writes the embedded seed data when the table is empty
// (initializes demo content on first startup).
func (m *TopicModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM topics`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count topics: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedTopics())
}

func scanTopic(scan func(dest ...interface{}) error) (*types.Topic, error) {
	t := &types.Topic{}
	var official int64
	if err := scan(&t.Id, &t.Name, &t.Description, &t.Icon, &t.CoverImage,
		&official, &t.PostCount, &t.FollowerCount, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	t.IsOfficial = official != 0
	return t, nil
}

func topicKey(id int64) string { return "id:" + strconv.FormatInt(id, 10) }

// getFromDB queries the database directly, bypassing the cache (the write
// path must be based on the truth in the DB).
func (m *TopicModel) getFromDB(id int64) (*types.Topic, error) {
	t, err := scanTopic(m.db.QueryRow(`SELECT `+topicColumns+` FROM topics WHERE id = ?`, id).Scan)
	if err == sql.ErrNoRows {
		return nil, ErrTopicNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query topic: %w", err)
	}
	return t, nil
}

// Get looks up a topic by id (reads the cache). A miss returns the
// ErrTopicNotFound sentinel.
func (m *TopicModel) Get(id int64) (*types.Topic, error) {
	key := topicKey(id)
	if cached, ok := m.cache.Get(key); ok {
		t := cached // Topic has no slice fields, so a value copy is already isolated
		return &t, nil
	}

	t, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Set(key, *t)
	return t, nil
}

// Create makes a new topic: TrimSpace on each field, zeroed counts,
// non-official, auto-increment primary key stored, and the new row's cache
// key invalidated (defending against same-id reconstruction).
func (m *TopicModel) Create(req *types.CreateTopicReq) (*types.Topic, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	t := &types.Topic{
		Name:          strings.TrimSpace(req.Name),
		Description:   strings.TrimSpace(req.Description),
		Icon:          strings.TrimSpace(req.Icon),
		CoverImage:    strings.TrimSpace(req.CoverImage),
		PostCount:     0,
		FollowerCount: 0,
		IsOfficial:    false,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	result, err := m.db.Exec(
		`INSERT INTO topics (name, description, icon, cover_image, is_official,
			post_count, follower_count, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Name, t.Description, t.Icon, t.CoverImage, boolToInt(t.IsOfficial),
		t.PostCount, t.FollowerCount, t.CreatedAt, t.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to write topic: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to get topic ID: %w", err)
	}
	t.Id = id

	m.cache.Delete(topicKey(id))
	return t, nil
}

// List filters topics by keyword (name/description, case-insensitive) and
// the official flag, with pagination clamping (offset<0 → 0; limit<=0 → 20)
// matching the original file store.
func (m *TopicModel) List(keyword string, isOfficial bool, limit, offset int64) ([]types.Topic, int64) {
	rows, err := m.db.Query(`SELECT ` + topicColumns + ` FROM topics ORDER BY id`)
	if err != nil {
		return nil, 0
	}
	defer rows.Close()

	kw := strings.ToLower(strings.TrimSpace(keyword))
	var filtered []types.Topic
	for rows.Next() {
		t, err := scanTopic(rows.Scan)
		if err != nil {
			return nil, 0
		}
		if isOfficial && !t.IsOfficial {
			continue
		}
		if kw != "" {
			if !strings.Contains(strings.ToLower(t.Name), kw) && !strings.Contains(strings.ToLower(t.Description), kw) {
				continue
			}
		}
		filtered = append(filtered, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0
	}

	total := int64(len(filtered))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}

	start := int(offset)
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + int(limit)
	if end > len(filtered) {
		end = len(filtered)
	}

	return filtered[start:end], total
}

// IncrementPostCount increments or decrements the post count (lower bound
// clamped at 0, UpdatedAt refreshed).
func (m *TopicModel) IncrementPostCount(topicId, delta int64) error {
	return m.incrementCount(`post_count`, topicId, delta)
}

// IncrementFollowerCount increments or decrements the follower count (lower
// bound clamped at 0, UpdatedAt refreshed).
func (m *TopicModel) IncrementFollowerCount(topicId, delta int64) error {
	return m.incrementCount(`follower_count`, topicId, delta)
}

func (m *TopicModel) incrementCount(column string, topicId, delta int64) error {
	result, err := m.db.Exec(
		`UPDATE topics SET `+column+` = CASE WHEN `+column+` + ? < 0 THEN 0 ELSE `+column+` + ? END,
		 updated_at = ? WHERE id = ?`,
		delta, delta, time.Now().UTC().Format(time.RFC3339), topicId,
	)
	if err != nil {
		return fmt.Errorf("failed to update topic counts: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("failed to confirm topic exists: %w", err)
	} else if n == 0 {
		return ErrTopicNotFound
	}

	m.cache.Delete(topicKey(topicId))
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// defaultSeedTopics are the two demo topics matching the original file store
// seed (timestamps taken at startup).
func defaultSeedTopics() []*types.Topic {
	now := time.Now().UTC().Format(time.RFC3339)
	return []*types.Topic{
		{
			Id:          1,
			Name:        "《黑神话：悟空》",               // i18n-keep
			Description: "讨论黑神话相关的一切：剧情、战斗、装备与周边", // i18n-keep
			IsOfficial:  true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			Id:          2,
			Name:        "开放世界",            // i18n-keep
			Description: "探索、支线、风景、任务路线分享", // i18n-keep
			IsOfficial:  false,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
}
