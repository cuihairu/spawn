package model

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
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
	defaultPostCacheTTL = 60 * time.Second
	defaultPostCacheMax = 4096
)

// PostModel data access layer for posts (MySQL/SQLite dual driver, schema in
// CreatePostsTable). Soft-delete semantics: Delete sets status='deleted' and
// keeps the row (ids are naturally never reused thanks to soft delete).
// Get reads the in-process cache (isolated value copies); the write path
// invalidates through a single point; no negative caching.
// List/Hot read everything and apply app-side filtering/sorting each time
// (with hotScore time decay); nothing is pushed down to SQL.
// Single-instance deployment with SQLite file/in-memory DB multi-connection
// isolation: the connection pool is clamped to 1.
type PostModel struct {
	db    *sql.DB
	cache *cache.Cache[string, types.Post]
}

// PostStore repository interface for posts: ServiceContext depends on the
// interface, and tests can inject failing implementations.
type PostStore interface {
	Create(topicId, authorId int64, authorName string, req *types.CreatePostReq) (*types.Post, error)
	Get(id int64) (*types.Post, error)
	IncrementViews(id int64) error
	Update(id, requesterId int64, req *types.UpdatePostReq) (*types.Post, error)
	Delete(id, requesterId int64) error
	// RemoveByModerator moderation action: no author check, straight soft
	// delete (status='deleted').
	RemoveByModerator(id int64) error
	Like(id, userId int64) (*types.Post, error)
	Share(id int64) (*types.Post, error)
	IncrementComments(id int64) (*types.Post, error)
	List(filter PostListFilter) ([]types.Post, int64)
	SearchPosts(query string, limit, offset int64) ([]types.Post, int64)
	ListByFollow(topicIds, authorIds []int64, limit, offset int64) ([]types.Post, int64)
	ListLikedPosts(userId, limit, offset int64) ([]types.Post, int64)
	Hot(limit int64) []types.Post
	HotForUser(followedTopicIds, followedAuthorIds []int64, limit int64) []types.Post
	// GP-307 official announcements: pinned ops slot, official-author flag,
	// announcement feed aggregation.
	SetPinned(id int64, pinned bool) error
	SetAuthorOfficial(id int64, official bool) error
	Announcements(limit int64) []types.Post
}

var _ PostStore = (*PostModel)(nil)

// NewPostModel creates a post model (cache enabled by default; connection
// pool clamped to 1)
func NewPostModel(db *sql.DB) *PostModel {
	db.SetMaxOpenConns(1)
	return &PostModel{
		db:    db,
		cache: cache.New[string, types.Post](defaultPostCacheTTL, defaultPostCacheMax),
	}
}

const postColumns = "id, topic_id, author_id, author_name, title, content, images, type, tags, view_count, like_count, comment_count, share_count, is_pinned, is_hot, status, created_at, updated_at, author_official"

// CreatePostsTable creates the posts table (used in development). It first
// tries the SQLite dialect and falls back to MySQL (same dual-format strategy
// as user-service.CreateUsersTable).
func (m *PostModel) CreatePostsTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS posts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			topic_id INTEGER NOT NULL DEFAULT 0,
			author_id INTEGER NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL DEFAULT '',
			title VARCHAR(256) NOT NULL,
			content TEXT NOT NULL,
			images TEXT NOT NULL,
			type VARCHAR(32) NOT NULL,
			tags TEXT NOT NULL,
			view_count INTEGER NOT NULL DEFAULT 0,
			like_count INTEGER NOT NULL DEFAULT 0,
			comment_count INTEGER NOT NULL DEFAULT 0,
			share_count INTEGER NOT NULL DEFAULT 0,
			is_pinned INTEGER NOT NULL DEFAULT 0,
			is_hot INTEGER NOT NULL DEFAULT 0,
			status VARCHAR(16) NOT NULL DEFAULT 'published',
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL,
			author_official INTEGER NOT NULL DEFAULT 0
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS posts (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				topic_id BIGINT NOT NULL DEFAULT 0,
				author_id BIGINT NOT NULL DEFAULT 0,
				author_name VARCHAR(64) NOT NULL DEFAULT '',
				title VARCHAR(256) NOT NULL,
				content TEXT NOT NULL,
				images TEXT NOT NULL,
				type VARCHAR(32) NOT NULL,
				tags TEXT NOT NULL,
				view_count INT NOT NULL DEFAULT 0,
				like_count INT NOT NULL DEFAULT 0,
				comment_count INT NOT NULL DEFAULT 0,
				share_count INT NOT NULL DEFAULT 0,
				is_pinned TINYINT NOT NULL DEFAULT 0,
				is_hot TINYINT NOT NULL DEFAULT 0,
				status VARCHAR(16) NOT NULL DEFAULT 'published',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				author_official TINYINT NOT NULL DEFAULT 0
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create posts table (tried SQLite and MySQL formats): %w", err)
		}
	}

	return m.migratePostColumns()
}

// migratePostColumns migrates columns on existing databases (GP-307
// author_official official-author flag): tries ALTER ADD COLUMN, and a
// "duplicate column"-style error means it already exists and counts as
// success (same probe as the game-catalog migration, once per dialect).
func (m *PostModel) migratePostColumns() error {
	var lastErr error
	for _, ddl := range []string{
		`ALTER TABLE posts ADD COLUMN author_official INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE posts ADD COLUMN author_official TINYINT NOT NULL DEFAULT 0`,
	} {
		if _, err := m.db.Exec(ddl); err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "duplicate column") || strings.Contains(msg, "already exists") {
				return nil
			}
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

// Seed writes posts from the given entries (explicitly preserving ids,
// skipping nil and non-positive ids), for embedded seed initialization and
// test loading.
func (m *PostModel) Seed(posts []*types.Post) error {
	for _, post := range posts {
		if post == nil || post.Id <= 0 {
			continue
		}
		if _, err := m.db.Exec(
			`INSERT INTO posts (`+postColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			post.Id, post.TopicId, post.AuthorId, post.AuthorName, post.Title, post.Content,
			encodeStringList(post.Images), post.Type, encodeStringList(post.Tags),
			post.ViewCount, post.LikeCount, post.CommentCount, post.ShareCount,
			boolToInt(post.IsPinned), boolToInt(post.IsHot), post.Status,
			post.CreatedAt, post.UpdatedAt, boolToInt(post.AuthorOfficial),
		); err != nil {
			return fmt.Errorf("failed to write post: %w", err)
		}
	}
	return nil
}

// SeedIfEmpty writes the embedded seed data when the table is empty
// (initializes demo content on first startup).
func (m *PostModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM posts`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count posts: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedPosts())
}

// encodeStringList serializes a string slice into JSON text (nil normalizes
// to an empty array).
func encodeStringList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// decodeStringList deserializes JSON text into a string slice (an empty
// string counts as an empty array).
func decodeStringList(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("failed to parse post array field: %w", err)
	}
	return list, nil
}

// clonePost deep-copies a Post value (slice fields are copied separately to
// eliminate alias sharing).
func clonePost(p types.Post) types.Post {
	p.Images = append([]string(nil), p.Images...)
	p.Tags = append([]string(nil), p.Tags...)
	return p
}

func postKey(id int64) string { return "id:" + strconv.FormatInt(id, 10) }

// scanPost row scan: decodes array columns plus boolean column conversion.
func scanPost(scan func(dest ...interface{}) error) (*types.Post, error) {
	p := &types.Post{}
	var images, tags string
	var pinned, hot, official int64
	if err := scan(&p.Id, &p.TopicId, &p.AuthorId, &p.AuthorName, &p.Title, &p.Content,
		&images, &p.Type, &tags, &p.ViewCount, &p.LikeCount, &p.CommentCount,
		&p.ShareCount, &pinned, &hot, &p.Status, &p.CreatedAt, &p.UpdatedAt, &official); err != nil {
		return nil, err
	}
	var err error
	if p.Images, err = decodeStringList(images); err != nil {
		return nil, err
	}
	if p.Tags, err = decodeStringList(tags); err != nil {
		return nil, err
	}
	p.IsPinned = pinned != 0
	p.IsHot = hot != 0
	p.AuthorOfficial = official != 0
	return p, nil
}

// getFromDB queries the database directly, bypassing the cache (the write
// path must be based on the truth in the DB).
func (m *PostModel) getFromDB(id int64) (*types.Post, error) {
	p, err := scanPost(m.db.QueryRow(`SELECT `+postColumns+` FROM posts WHERE id = ?`, id).Scan)
	if err == sql.ErrNoRows {
		return nil, ErrPostNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query post: %w", err)
	}
	if p.Status == "deleted" {
		return nil, ErrPostNotFound
	}
	return p, nil
}

// Get looks up a post by id (reads the cache). Deleted and missing rows
// alike return the ErrPostNotFound sentinel.
func (m *PostModel) Get(id int64) (*types.Post, error) {
	key := postKey(id)
	if cached, ok := m.cache.Get(key); ok {
		p := clonePost(cached) // value copy: slice fields deep-copied so caller edits never flow back into the cache
		return &p, nil
	}

	p, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Set(key, clonePost(*p))
	return p, nil
}

// Create makes a new post: TrimSpace on text, type defaults to discussion,
// counts zeroed, status published, auto-increment primary key stored, and the
// new row's cache key invalidated (defending against same-id reconstruction).
// author_official defaults to 0; the official-author flag is set afterwards
// by SetAuthorOfficial with role authority (GP-307).
func (m *PostModel) Create(topicId, authorId int64, authorName string, req *types.CreatePostReq) (*types.Post, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	postType := strings.TrimSpace(req.Type)
	if postType == "" {
		postType = "discussion"
	}

	p := &types.Post{
		TopicId:    topicId,
		AuthorId:   authorId,
		AuthorName: strings.TrimSpace(authorName),
		Title:      strings.TrimSpace(req.Title),
		Content:    strings.TrimSpace(req.Content),
		Images:     req.Images,
		Type:       postType,
		Tags:       req.Tags,
		Status:     "published",
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	result, err := m.db.Exec(
		`INSERT INTO posts (topic_id, author_id, author_name, title, content, images,
			type, tags, view_count, like_count, comment_count, share_count,
			is_pinned, is_hot, status, created_at, updated_at, author_official)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TopicId, p.AuthorId, p.AuthorName, p.Title, p.Content,
		encodeStringList(p.Images), p.Type, encodeStringList(p.Tags),
		0, 0, 0, 0, 0, 0, p.Status, p.CreatedAt, p.UpdatedAt, 0,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to write post: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to get post ID: %w", err)
	}
	p.Id = id

	m.cache.Delete(postKey(id))
	return p, nil
}

// IncrementViews increments the view count (deleted → ErrPostNotFound).
func (m *PostModel) IncrementViews(id int64) error {
	p, err := m.getFromDB(id)
	if err != nil {
		return err
	}
	if _, err := m.db.Exec(`UPDATE posts SET view_count = view_count + 1 WHERE id = ?`, p.Id); err != nil {
		return fmt.Errorf("failed to increment post view count: %w", err)
	}

	m.cache.Delete(postKey(id))
	return nil
}

// Update only the author may edit: title/content take effect when TrimSpace
// leaves them non-empty, images/tags when non-nil; UpdatedAt is refreshed.
// It reads the DB truth first, bypassing the cache, before mutating.
func (m *PostModel) Update(id, requesterId int64, req *types.UpdatePostReq) (*types.Post, error) {
	p, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}
	if p.AuthorId != requesterId {
		return nil, ErrPermissionDenied
	}

	if title := strings.TrimSpace(req.Title); title != "" {
		p.Title = title
	}
	if content := strings.TrimSpace(req.Content); content != "" {
		p.Content = content
	}
	if req.Images != nil {
		p.Images = req.Images
	}
	if req.Tags != nil {
		p.Tags = req.Tags
	}
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	if _, err := m.db.Exec(
		`UPDATE posts SET title = ?, content = ?, images = ?, tags = ?, updated_at = ? WHERE id = ?`,
		p.Title, p.Content, encodeStringList(p.Images), encodeStringList(p.Tags),
		p.UpdatedAt, id,
	); err != nil {
		return nil, fmt.Errorf("failed to update post: %w", err)
	}

	m.cache.Delete(postKey(id))
	return p, nil
}

// Delete soft-deletes: status set to deleted (by the author), row kept.
func (m *PostModel) Delete(id, requesterId int64) error {
	p, err := m.getFromDB(id)
	if err != nil {
		return err
	}
	if p.AuthorId != requesterId {
		return ErrPermissionDenied
	}

	if _, err := m.db.Exec(
		`UPDATE posts SET status = 'deleted', updated_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), id,
	); err != nil {
		return fmt.Errorf("failed to delete post: %w", err)
	}

	m.cache.Delete(postKey(id))
	return nil
}

// RemoveByModerator is the moderation-specific path: no author check,
// straight soft delete plus cache invalidation.
func (m *PostModel) RemoveByModerator(id int64) error {
	if _, err := m.getFromDB(id); err != nil {
		return err
	}
	if _, err := m.db.Exec(
		`UPDATE posts SET status = 'deleted', updated_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), id,
	); err != nil {
		return fmt.Errorf("failed to remove post: %w", err)
	}
	m.cache.Delete(postKey(id))
	return nil
}

// Like adds a like and returns the latest post. Idempotent as a whole (README
// endpoint contract): one relation row lands (post_likes unique key guards
// against duplicates and backs the "my likes" query), the counter increments
// only when the relation is newly inserted, and repeat likes leave the count
// unchanged.
func (m *PostModel) Like(id, userId int64) (*types.Post, error) {
	if _, err := m.getFromDB(id); err != nil {
		return nil, err
	}
	inserted, err := m.insertLikeRelation(userId, id)
	if err != nil {
		return nil, err
	}
	if inserted {
		if _, err := m.db.Exec(`UPDATE posts SET like_count = like_count + 1 WHERE id = ?`, id); err != nil {
			return nil, fmt.Errorf("failed to like post: %w", err)
		}
	}

	p, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Delete(postKey(id))
	return p, nil
}

// insertLikeRelation idempotently inserts a like relation and returns whether
// it was newly inserted (false on a repeat like).
// SQLite uses INSERT OR IGNORE, falling back to INSERT IGNORE when the MySQL
// syntax fails.
func (m *PostModel) insertLikeRelation(userId, postId int64) (bool, error) {
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO post_likes (user_id, post_id, created_at) VALUES (?, ?, ?)`,
		userId, postId, time.Now().UTC().Format(time.RFC3339),
	)
	if err == nil {
		inserted, raErr := res.RowsAffected()
		if raErr != nil {
			return false, fmt.Errorf("failed to record like relation: %w", raErr)
		}
		return inserted == 1, nil
	}
	res, retryErr := m.db.Exec(
		`INSERT IGNORE INTO post_likes (user_id, post_id, created_at) VALUES (?, ?, ?)`,
		userId, postId, time.Now().UTC().Format(time.RFC3339),
	)
	if retryErr != nil {
		return false, fmt.Errorf("failed to record like relation (SQLite: %v; MySQL: %w)", err, retryErr)
	}
	inserted, raErr := res.RowsAffected()
	if raErr != nil {
		return false, fmt.Errorf("failed to record like relation: %w", raErr)
	}
	return inserted == 1, nil
}

// SearchPosts keyword search (substring match on title/body,
// case-insensitive, published only). It follows the same app-side filtering
// approach as List/Hot (filter in memory after reading everything, nothing
// pushed down to SQL, identical behavior on both drivers); results are id
// descending (newest first), and an empty normalized q returns an empty
// result set. Elasticsearch is the scale-up path (README pending), and the
// current approach is fine for file-store-sized data.
func (m *PostModel) SearchPosts(query string, limit, offset int64) ([]types.Post, int64) {
	posts := m.allVisible()
	if posts == nil {
		return nil, 0
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, 0
	}

	var matched []types.Post
	for _, p := range posts {
		if p.Status != "published" {
			continue
		}
		if !strings.Contains(strings.ToLower(p.Title), q) &&
			!strings.Contains(strings.ToLower(p.Content), q) {
			continue
		}
		matched = append(matched, p)
	}

	// id descending: newest first (ids increase monotonically, consistent
	// with soft delete never reusing ids)
	sort.Slice(matched, func(i, j int) bool { return matched[i].Id > matched[j].Id })

	total := int64(len(matched))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}
	start := int(offset)
	if start > len(matched) {
		start = len(matched)
	}
	end := start + int(limit)
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], total
}

// CreatePostLikesTable creates the like-relation table (used in development).
// It first tries the SQLite dialect and falls back to MySQL (same dual-format
// strategy as the posts table).
func (m *PostModel) CreatePostLikesTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS post_likes (
			user_id INTEGER NOT NULL,
			post_id INTEGER NOT NULL,
			created_at VARCHAR(32) NOT NULL,
			UNIQUE (user_id, post_id)
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS post_likes (
				user_id BIGINT NOT NULL,
				post_id BIGINT NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_user_post (user_id, post_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create post_likes table (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// ListLikedPosts lists my likes: the like-relation table joined with posts,
// paginated by like time descending, excluding deleted posts; clamp/empty-set
// semantics match List/ListByFollow.
func (m *PostModel) ListLikedPosts(userId, limit, offset int64) ([]types.Post, int64) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}

	rows, err := m.db.Query(
		`SELECT p.id, p.topic_id, p.author_id, p.author_name, p.title, p.content, p.images,
			p.type, p.tags, p.view_count, p.like_count, p.comment_count, p.share_count,
			p.is_pinned, p.is_hot, p.status, p.created_at, p.updated_at, p.author_official
		 FROM post_likes pl
		 JOIN posts p ON p.id = pl.post_id
		 WHERE pl.user_id = ? AND p.status != 'deleted'
		 ORDER BY pl.created_at DESC, pl.post_id DESC
		 LIMIT ? OFFSET ?`,
		userId, limit, offset,
	)
	if err != nil {
		// missing table (old DB not migrated): degrade to an empty set, never
		// block reads
		return nil, 0
	}
	defer rows.Close()

	var posts []types.Post
	for rows.Next() {
		p, err := scanPost(rows.Scan)
		if err != nil {
			return nil, 0
		}
		posts = append(posts, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0
	}
	if posts == nil {
		posts = []types.Post{}
	}

	var total int64
	if err := m.db.QueryRow(
		`SELECT COUNT(*) FROM post_likes pl JOIN posts p ON p.id = pl.post_id
		 WHERE pl.user_id = ? AND p.status != 'deleted'`,
		userId,
	).Scan(&total); err != nil {
		total = 0
	}

	return posts, total
}

// Share increments the share count and returns the latest post.
func (m *PostModel) Share(id int64) (*types.Post, error) {
	if _, err := m.getFromDB(id); err != nil {
		return nil, err
	}
	if _, err := m.db.Exec(`UPDATE posts SET share_count = share_count + 1 WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("failed to increment post share count: %w", err)
	}

	p, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Delete(postKey(id))
	return p, nil
}

// IncrementComments increments the post comment count (called after posting a
// comment; monotonic because there is no comment-removal endpoint).
func (m *PostModel) IncrementComments(id int64) (*types.Post, error) {
	if _, err := m.getFromDB(id); err != nil {
		return nil, err
	}
	if _, err := m.db.Exec(`UPDATE posts SET comment_count = comment_count + 1 WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("failed to increment post comment count: %w", err)
	}

	p, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Delete(postKey(id))
	return p, nil
}

// SetPinned pins/unpins a post (GP-307 official announcement ops slot, called
// from the admin surface). Idempotent (setting the same value again
// succeeds); a missing/deleted post returns ErrPostNotFound.
func (m *PostModel) SetPinned(id int64, pinned bool) error {
	if _, err := m.getFromDB(id); err != nil {
		return err
	}
	if _, err := m.db.Exec(`UPDATE posts SET is_pinned = ?, updated_at = ? WHERE id = ?`,
		boolToInt(pinned), time.Now().UTC().Format(time.RFC3339), id); err != nil {
		return fmt.Errorf("failed to update post pinned state: %w", err)
	}
	m.cache.Delete(postKey(id))
	return nil
}

// SetAuthorOfficial sets or clears the official-author flag (GP-307: an
// admin's post is an official post; called by the creation logic with role
// authority; idempotent).
func (m *PostModel) SetAuthorOfficial(id int64, official bool) error {
	if _, err := m.db.Exec(`UPDATE posts SET author_official = ? WHERE id = ?`,
		boolToInt(official), id); err != nil {
		return fmt.Errorf("failed to update post official flag: %w", err)
	}
	m.cache.Delete(postKey(id))
	return nil
}

// Announcements lists official announcements (GP-307 announcement feed):
// author_official=1 and published, pinned first with the rest id descending
// (newest announcement first), limit clamped to ≤50.
func (m *PostModel) Announcements(limit int64) []types.Post {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := m.db.Query(
		`SELECT `+postColumns+` FROM posts
		 WHERE status = 'published' AND author_official = 1
		 ORDER BY is_pinned DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := make([]types.Post, 0, limit)
	for rows.Next() {
		p, err := scanPost(rows.Scan)
		if err != nil {
			return nil
		}
		out = append(out, clonePost(*p))
	}
	return out
}

// PostListFilter holds list filtering criteria (fields match the original
// file store).
type PostListFilter struct {
	TopicId  int64
	AuthorId int64
	Type     string
	Status   string
	IsHot    bool
	Limit    int64
	Offset   int64
}

// List lists posts by filter criteria (soft-deleted rows excluded; status
// defaults to published; pagination clamped with offset<0 → 0 and limit<=0
// → 20, matching the original file store). Filters run app-side after
// reading everything.
func (m *PostModel) List(filter PostListFilter) ([]types.Post, int64) {
	posts := m.allVisible()
	if posts == nil {
		return nil, 0
	}

	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = "published"
	}

	var filtered []types.Post
	for _, p := range posts {
		if status != "" && p.Status != status {
			continue
		}
		if filter.TopicId > 0 && p.TopicId != filter.TopicId {
			continue
		}
		if filter.AuthorId > 0 && p.AuthorId != filter.AuthorId {
			continue
		}
		if t := strings.TrimSpace(filter.Type); t != "" && p.Type != t {
			continue
		}
		if filter.IsHot {
			if hotScore(p) <= 0 {
				continue
			}
		}
		filtered = append(filtered, p)
	}

	total := int64(len(filtered))
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}

	start := int(filter.Offset)
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + int(filter.Limit)
	if end > len(filtered) {
		end = len(filtered)
	}

	return filtered[start:end], total
}

// ListByFollow is the follow-feed query (M3): posts whose topic or author is
// followed (union, deduplicated), published only, created_at descending with
// id descending as the stable tiebreak; pagination clamping matches List
// (offset<0 → 0, limit<=0 → 20). An empty follow set yields an empty result
// (the caller renders the empty state). Read failures return nil (same
// empty-set degradation as List).
func (m *PostModel) ListByFollow(topicIds, authorIds []int64, limit, offset int64) ([]types.Post, int64) {
	posts := m.allVisible()
	if posts == nil {
		return nil, 0
	}

	topicSet := make(map[int64]struct{}, len(topicIds))
	for _, id := range topicIds {
		topicSet[id] = struct{}{}
	}
	authorSet := make(map[int64]struct{}, len(authorIds))
	for _, id := range authorIds {
		authorSet[id] = struct{}{}
	}

	var filtered []types.Post
	for _, p := range posts {
		if p.Status != "published" {
			continue
		}
		_, inTopic := topicSet[p.TopicId]
		_, inAuthor := authorSet[p.AuthorId]
		if !inTopic && !inAuthor {
			continue
		}
		filtered = append(filtered, p)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].CreatedAt != filtered[j].CreatedAt {
			return filtered[i].CreatedAt > filtered[j].CreatedAt
		}
		return filtered[i].Id > filtered[j].Id
	})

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

// Hot is the hot list: published candidates ordered pinned-first plus
// hotScore descending, limit<=0 falls back to 20, and value copies with
// IsHot=true are returned. Read failures return nil (same empty-set
// degradation as List).
func (m *PostModel) Hot(limit int64) []types.Post {
	return m.hotRanked(limit, nil)
}

// HotForUser is the personalized hot list: posts matching a followed topic
// or followed author get a ×1.5 score boost, everything else matches Hot.
// The follow sets are fetched from FollowStore by the logic layer and passed
// in; the model layer stays unaware of the follow graph.
func (m *PostModel) HotForUser(followedTopicIds, followedAuthorIds []int64, limit int64) []types.Post {
	topics := make(map[int64]bool, len(followedTopicIds))
	for _, id := range followedTopicIds {
		topics[id] = true
	}
	authors := make(map[int64]bool, len(followedAuthorIds))
	for _, id := range followedAuthorIds {
		authors[id] = true
	}
	return m.hotRanked(limit, func(p *types.Post) bool {
		return topics[p.TopicId] || authors[p.AuthorId]
	})
}

// hotRanked is the shared hot-list skeleton: published candidates → pinned
// first plus weighted score descending → truncate and flag IsHot. boost is
// the follow-boost predicate (nil = pure hot score).
func (m *PostModel) hotRanked(limit int64, boost func(*types.Post) bool) []types.Post {
	posts := m.allVisible()
	if posts == nil {
		return nil
	}

	var candidates []types.Post
	for _, p := range posts {
		if p.Status != "published" {
			continue
		}
		candidates = append(candidates, p)
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		pi, pj := &candidates[i], &candidates[j]
		if pi.IsPinned != pj.IsPinned {
			return pi.IsPinned
		}
		si, sj := hotScore(*pi), hotScore(*pj)
		if boost != nil {
			if boost(pi) {
				si *= 1.5
			}
			if boost(pj) {
				sj *= 1.5
			}
		}
		return si > sj
	})

	if limit <= 0 {
		limit = 20
	}
	if int(limit) > len(candidates) {
		limit = int64(len(candidates))
	}

	out := make([]types.Post, 0, limit)
	for _, p := range candidates[:limit] {
		p.IsHot = true
		out = append(out, p)
	}
	return out
}

// allVisible reads all non-deleted posts, id ascending -- the original file
// store used insertion order, auto-increment ids are strictly monotonic, so
// id order equals insertion order with zero semantic drift. Read failures
// return nil (List/Hot degrade to an empty set, matching the original file
// store's read-error behavior).
func (m *PostModel) allVisible() []types.Post {
	rows, err := m.db.Query(`SELECT ` + postColumns + ` FROM posts ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var posts []types.Post
	for rows.Next() {
		p, err := scanPost(rows.Scan)
		if err != nil {
			return nil
		}
		if p.Status == "deleted" {
			continue
		}
		posts = append(posts, *p)
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return posts
}

// hotScore is the hotness score: engagement weighted, then time-decayed by
// post age (see below), matching the original file store.
func hotScore(p types.Post) float64 {
	// Engagement weighting plus log damping on views: log2(1+n) for view
	// count, so farming views has diminishing returns (the old version counted
	// views linearly and let high-view low-engagement posts outrank
	// high-engagement ones).
	base := float64(p.LikeCount*3+p.CommentCount*5+p.ShareCount*7) +
		math.Log2(1+float64(p.ViewCount))

	createdAt, err := time.Parse(time.RFC3339, p.CreatedAt)
	if err != nil {
		return base
	}
	hours := time.Since(createdAt).Hours()

	// Smooth gravity decay (ageHours+2)^1.2: replaces the old stepped × linear
	// double decay; monotonic with no cliffs (the old version jumped at the
	// 24h/72h/7d boundaries).
	return base / math.Pow(hours+2, 1.2)
}

// defaultSeedPosts are the two demo posts matching the original file store
// seed (timestamps taken at startup).
func defaultSeedPosts() []*types.Post {
	now := time.Now().UTC().Format(time.RFC3339)
	return []*types.Post{
		{
			Id:         1,
			TopicId:    1,
			AuthorId:   1001,
			AuthorName: "demo",
			Title:      "开荒建议：先别急着刷装",                // i18n-keep
			Content:    "前期把基础动作和怪物招式学会，比盲目堆数值更重要……", // i18n-keep
			Type:       "discussion",
			Tags:       []string{"新手", "开荒"}, // i18n-keep
			ViewCount:  120,
			LikeCount:  15,
			ShareCount: 3,
			Status:     "published",
			CreatedAt:  now,
			UpdatedAt:  now,
		},
		{
			Id:         2,
			TopicId:    2,
			AuthorId:   1002,
			AuthorName: "tester",
			Title:      "开放世界跑图路线分享",                  // i18n-keep
			Content:    "这是一条相对舒服的前期跑图路线，兼顾资源与战斗难度……", // i18n-keep
			Type:       "share",
			Tags:       []string{"跑图", "路线"}, // i18n-keep
			ViewCount:  340,
			LikeCount:  44,
			ShareCount: 9,
			Status:     "published",
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	}
}
