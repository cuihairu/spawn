package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/content-service/internal/cache"
)

var ErrGuideNotFound = errors.New("guide not found")

type Guide struct {
	Id          int64    `json:"id"`
	GameId      string   `json:"game_id"`
	GameTitle   string   `json:"game_title"`
	Title       string   `json:"title"`
	Content     string   `json:"content"`
	Format      string   `json:"format"` // text/markdown, default text
	Summary     string   `json:"summary"`
	CoverImage  string   `json:"cover_image"`
	AuthorId    int64    `json:"author_id"`
	AuthorName  string   `json:"author_name"`
	Tags        []string `json:"tags"`
	Views       int      `json:"views"`
	Likes       int      `json:"likes"`
	IsPublished bool     `json:"is_published"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

type GuideFilter struct {
	GameId        string
	AuthorId      int64
	Tag           string
	Keyword       string
	Sort          string // ""=default id ascending; newest/likes/views
	Page          int
	PageSize      int
	PublishedOnly bool
}

// Cache params: in-process TTL+LRU (design rationale in docs/development-guide.md,
// "Database Integration -> Design Decisions"). The 60s TTL also backstops eventual
// consistency for any missed invalidation.
const (
	defaultGuideCacheTTL = 60 * time.Second
	defaultGuideCacheMax = 4096
)

// GuideModel guide data access layer (dual MySQL/SQLite driver; schema in
// CreateGuidesTable). Get reads the in-process cache; Create/Update/Publish/
// Like/IncrementViews go through unified invalidation; no negative caching
// (not-found/errors are not cached). List reads all rows then filters in the
// app layer — guides are on the order of hundreds of rows and pagination
// clamping semantics must match the original in-memory repo, so it is not
// pushed down to SQL. Single-instance deployment + multi-connection isolation
// for SQLite file/in-memory DBs: pool clamped to 1, serializing DB access
// (low write rate, not a bottleneck).
type GuideModel struct {
	db    *sql.DB
	cache *cache.Cache[string, Guide]
}

// GuideStore guide repository interface: ServiceContext depends on the
// interface so tests can inject fault implementations.
type GuideStore interface {
	List(filter GuideFilter) ([]*Guide, int)
	Get(id int64) (*Guide, error)
	Create(guide *Guide) (*Guide, error)
	Update(id int64, updates map[string]interface{}) (*Guide, error)
	Publish(id int64) error
	Like(id int64) (int, error)
	IncrementViews(id int64) error
}

var _ GuideStore = (*GuideModel)(nil)

// NewGuideModel creates the guide model (cache on by default; pool clamped to 1)
func NewGuideModel(db *sql.DB) *GuideModel {
	db.SetMaxOpenConns(1)
	return &GuideModel{
		db:    db,
		cache: cache.New[string, Guide](defaultGuideCacheTTL, defaultGuideCacheMax),
	}
}

const guideColumns = "id, game_id, game_title, title, content, format, summary, cover_image, author_id, author_name, tags, views, likes, is_published, created_at, updated_at"

// CreateGuidesTable creates the guides table (for development). Tries the
// SQLite dialect first, falls back to MySQL on failure (same dual-format
// strategy as user-service.CreateUsersTable).
func (m *GuideModel) CreateGuidesTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS guides (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			game_id VARCHAR(64) NOT NULL,
			game_title VARCHAR(256) NOT NULL,
			title VARCHAR(256) NOT NULL,
			content TEXT NOT NULL,
			format VARCHAR(16) NOT NULL DEFAULT 'text',
			summary VARCHAR(1024) NOT NULL,
			cover_image VARCHAR(512) NOT NULL,
			author_id INTEGER NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL,
			tags VARCHAR(512) NOT NULL,
			views INTEGER NOT NULL DEFAULT 0,
			likes INTEGER NOT NULL DEFAULT 0,
			is_published INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS guides (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				game_title VARCHAR(256) NOT NULL,
				title VARCHAR(256) NOT NULL,
				content TEXT NOT NULL,
				format VARCHAR(16) NOT NULL DEFAULT 'text',
				summary VARCHAR(1024) NOT NULL,
				cover_image VARCHAR(512) NOT NULL,
				author_id BIGINT NOT NULL DEFAULT 0,
				author_name VARCHAR(64) NOT NULL,
				tags VARCHAR(512) NOT NULL,
				views INT NOT NULL DEFAULT 0,
				likes INT NOT NULL DEFAULT 0,
				is_published TINYINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("create guides table failed (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// Seed inserts guides from the given entries (explicitly preserving id,
// skipping nil and non-positive ids), for embedded seed init and test loading.
func (m *GuideModel) Seed(guides []*Guide) error {
	for _, guide := range guides {
		if guide == nil || guide.Id <= 0 {
			continue
		}
		if err := m.insertRow(guide); err != nil {
			return err
		}
	}
	return nil
}

// SeedIfEmpty writes embedded seed data when the table is empty (demo content
// on first startup).
func (m *GuideModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM guides`).Scan(&count); err != nil {
		return fmt.Errorf("count guides failed: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedGuides())
}

func (m *GuideModel) insertRow(guide *Guide) error {
	// Seed preserves id explicitly (autoincrement continues after the max id),
	// matching the original in-memory repo load semantics
	if guide.Format == "" {
		guide.Format = "text"
	}
	_, err := m.db.Exec(
		`INSERT INTO guides (id, game_id, game_title, title, content, format, summary, cover_image,
			author_id, author_name, tags, views, likes, is_published, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		guide.Id, guide.GameId, guide.GameTitle, guide.Title, guide.Content, guide.Format,
		guide.Summary, guide.CoverImage, guide.AuthorId, guide.AuthorName,
		encodeStringList(guide.Tags), guide.Views, guide.Likes, boolToInt(guide.IsPublished),
		guide.CreatedAt, guide.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert guide failed: %w", err)
	}
	return nil
}

// encodeStringList serializes a string slice to JSON text (nil normalized to
// an empty array).
func encodeStringList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// decodeStringList deserializes JSON text into a string slice (empty string
// treated as an empty array).
func decodeStringList(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("decode guide array field failed: %w", err)
	}
	return list, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cloneGuide deep-copies a Guide value (slice fields copied separately, no
// aliasing).
func cloneGuide(g Guide) Guide {
	g.Tags = append([]string(nil), g.Tags...)
	return g
}

func guideKey(id int64) string { return "id:" + strconv.FormatInt(id, 10) }

// getFromDB queries the DB directly, bypassing the cache (write paths must
// use persisted truth).
func (m *GuideModel) getFromDB(id int64) (*Guide, error) {
	guide := &Guide{}
	var tags string
	var published int64
	err := m.db.QueryRow(`SELECT `+guideColumns+` FROM guides WHERE id = ?`, id).
		Scan(&guide.Id, &guide.GameId, &guide.GameTitle, &guide.Title, &guide.Content,
			&guide.Format, &guide.Summary, &guide.CoverImage, &guide.AuthorId, &guide.AuthorName,
			&tags, &guide.Views, &guide.Likes, &published, &guide.CreatedAt, &guide.UpdatedAt)

	if err == sql.ErrNoRows {
		return nil, ErrGuideNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query guide failed: %w", err)
	}
	if guide.Tags, err = decodeStringList(tags); err != nil {
		return nil, err
	}
	guide.IsPublished = published != 0
	return guide, nil
}

// Get finds a guide by id (cache-first). Returns the ErrGuideNotFound sentinel
// on miss.
func (m *GuideModel) Get(id int64) (*Guide, error) {
	key := guideKey(id)
	if cached, ok := m.cache.Get(key); ok {
		guide := cloneGuide(cached) // value copy: slice fields deep-copied, caller mutations never leak into the cache
		return &guide, nil
	}

	guide, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	m.cache.Set(key, cloneGuide(*guide))
	return guide, nil
}

// Create makes a new guide: resets counters and publish state, writes RFC3339
// timestamps, inserts with an autoincrement PK, and invalidates the new row's
// cache key (no negative cache, usually nothing to delete; guards the same-id
// rebuild path).
func (m *GuideModel) Create(guide *Guide) (*Guide, error) {
	if guide == nil {
		return nil, errors.New("guide payload required")
	}

	now := time.Now().Format(time.RFC3339)
	guide.Id = 0
	guide.CreatedAt = now
	guide.UpdatedAt = now
	guide.Views = 0
	guide.Likes = 0
	guide.IsPublished = false
	if guide.Format == "" {
		guide.Format = "text"
	}

	result, err := m.db.Exec(
		`INSERT INTO guides (game_id, game_title, title, content, format, summary, cover_image,
			author_id, author_name, tags, views, likes, is_published, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		guide.GameId, guide.GameTitle, guide.Title, guide.Content, guide.Format, guide.Summary,
		guide.CoverImage, guide.AuthorId, guide.AuthorName,
		encodeStringList(guide.Tags), guide.Views, guide.Likes, boolToInt(guide.IsPublished),
		guide.CreatedAt, guide.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert guide failed: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("get guide id failed: %w", err)
	}
	guide.Id = id

	m.cache.Delete(guideKey(id))
	return guide, nil
}

// Update applies field-level updates: title/content only when non-empty,
// summary/cover_image on any string (clearing allowed), tags only from
// []string; UpdatedAt refreshed. Reads persisted truth bypassing the cache
// first, matching the original in-memory repo.
func (m *GuideModel) Update(id int64, updates map[string]interface{}) (*Guide, error) {
	guide, err := m.getFromDB(id)
	if err != nil {
		return nil, err
	}

	if title, ok := updates["title"].(string); ok && title != "" {
		guide.Title = title
	}
	if content, ok := updates["content"].(string); ok && content != "" {
		guide.Content = content
	}
	if format, ok := updates["format"].(string); ok {
		guide.Format = format
	}
	if summary, ok := updates["summary"].(string); ok {
		guide.Summary = summary
	}
	if coverImage, ok := updates["cover_image"].(string); ok {
		guide.CoverImage = coverImage
	}
	if tags, ok := updates["tags"].([]string); ok {
		guide.Tags = tags
	}

	guide.UpdatedAt = time.Now().Format(time.RFC3339)

	if _, err := m.db.Exec(
		`UPDATE guides SET title = ?, content = ?, format = ?, summary = ?, cover_image = ?, tags = ?, updated_at = ?
		 WHERE id = ?`,
		guide.Title, guide.Content, guide.Format, guide.Summary, guide.CoverImage,
		encodeStringList(guide.Tags), guide.UpdatedAt, id,
	); err != nil {
		return nil, fmt.Errorf("update guide failed: %w", err)
	}

	m.cache.Delete(guideKey(id))
	return guide, nil
}

// Publish publishes a guide (is_published=1, UpdatedAt refreshed).
func (m *GuideModel) Publish(id int64) error {
	result, err := m.db.Exec(
		`UPDATE guides SET is_published = 1, updated_at = ? WHERE id = ?`,
		time.Now().Format(time.RFC3339), id,
	)
	if err != nil {
		return fmt.Errorf("publish guide failed: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("confirm guide exists failed: %w", err)
	} else if n == 0 {
		return ErrGuideNotFound
	}

	m.cache.Delete(guideKey(id))
	return nil
}

// Like likes a guide and returns the latest count.
func (m *GuideModel) Like(id int64) (int, error) {
	result, err := m.db.Exec(`UPDATE guides SET likes = likes + 1 WHERE id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("like guide failed: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, fmt.Errorf("confirm guide exists failed: %w", err)
	} else if n == 0 {
		return 0, ErrGuideNotFound
	}

	var likes int
	if err := m.db.QueryRow(`SELECT likes FROM guides WHERE id = ?`, id).Scan(&likes); err != nil {
		return 0, fmt.Errorf("query guide likes failed: %w", err)
	}

	m.cache.Delete(guideKey(id))
	return likes, nil
}

// IncrementViews increments the view count.
func (m *GuideModel) IncrementViews(id int64) error {
	result, err := m.db.Exec(`UPDATE guides SET views = views + 1 WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("increment guide views failed: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("confirm guide exists failed: %w", err)
	} else if n == 0 {
		return ErrGuideNotFound
	}

	m.cache.Delete(guideKey(id))
	return nil
}

// all reads the full guide catalog ordered by id ascending — the original
// in-memory repo used insertion order; autoincrement ids are monotonic so id
// order strictly equals insertion order, zero semantic drift.
func (m *GuideModel) all() ([]*Guide, error) {
	rows, err := m.db.Query(`SELECT ` + guideColumns + ` FROM guides ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query guide list failed: %w", err)
	}
	defer rows.Close()

	var guides []*Guide
	for rows.Next() {
		guide := &Guide{}
		var tags string
		var published int64
		if err := rows.Scan(&guide.Id, &guide.GameId, &guide.GameTitle, &guide.Title,
			&guide.Content, &guide.Format, &guide.Summary, &guide.CoverImage, &guide.AuthorId,
			&guide.AuthorName, &tags, &guide.Views, &guide.Likes, &published,
			&guide.CreatedAt, &guide.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan guide row failed: %w", err)
		}
		if guide.Tags, err = decodeStringList(tags); err != nil {
			return nil, err
		}
		guide.IsPublished = published != 0
		guides = append(guides, guide)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate guide rows failed: %w", err)
	}
	return guides, nil
}

// List lists guides by filter (in-app filtering + pagination clamping, invalid
// page/size degrade safely).
func (m *GuideModel) List(filter GuideFilter) ([]*Guide, int) {
	guides, err := m.all()
	if err != nil {
		return nil, 0
	}

	var filtered []*Guide
	for _, guide := range guides {
		if guide == nil {
			continue
		}
		if !matchesGuide(guide, filter) {
			continue
		}
		filtered = append(filtered, guide)
	}

	sortGuides(filtered, filter.Sort)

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

	result := make([]*Guide, end-start)
	copy(result, filtered[start:end])

	return result, total
}

// sortGuides sorts in place: newest=new-to-old, likes/views=descending, ties
// broken by id ascending; unknown or empty values keep the default id
// ascending order unchanged.
func sortGuides(guides []*Guide, sortKey string) {
	less := func(a, b *Guide) bool { return a.Id < b.Id }
	switch sortKey {
	case "newest":
		less = func(a, b *Guide) bool { return a.Id > b.Id }
	case "likes":
		less = func(a, b *Guide) bool {
			if a.Likes != b.Likes {
				return a.Likes > b.Likes
			}
			return a.Id < b.Id
		}
	case "views":
		less = func(a, b *Guide) bool {
			if a.Views != b.Views {
				return a.Views > b.Views
			}
			return a.Id < b.Id
		}
	default:
		return
	}
	sort.SliceStable(guides, func(i, j int) bool { return less(guides[i], guides[j]) })
}

func matchesGuide(guide *Guide, filter GuideFilter) bool {
	if filter.GameId != "" && guide.GameId != filter.GameId {
		return false
	}

	if filter.PublishedOnly && !guide.IsPublished {
		return false
	}

	if filter.AuthorId > 0 && guide.AuthorId != filter.AuthorId {
		return false
	}

	if filter.Tag != "" {
		found := false
		for _, tag := range guide.Tags {
			if tag == filter.Tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	// Keyword: matches when title/summary/content contains it (case-insensitive,
	// blank keyword is a no-op).
	if filter.Keyword != "" {
		kw := strings.ToLower(filter.Keyword)
		if !strings.Contains(strings.ToLower(guide.Title+" "+guide.Summary+" "+guide.Content), kw) {
			return false
		}
	}

	return true
}

func defaultSeedGuides() []*Guide {
	return []*Guide{
		{
			Id:          1,
			GameId:      "game-elden-ring",
			GameTitle:   "Elden Ring",
			Title:       "新手入门指南：如何在交界地存活下来",                                // i18n-keep
			Content:     "艾尔登法环对新手来说可能很有挑战性。本指南将帮助你了解基础机制、职业选择和前期区域探索技巧...", // i18n-keep
			Summary:     "完整的新手生存指南，包含职业推荐和探索路线",                            // i18n-keep
			CoverImage:  "https://images.tappi.dev/guide-elden-ring-1.jpg",
			AuthorId:    1001,
			AuthorName:  "魂系老猎人",                    // i18n-keep
			Tags:        []string{"新手", "入门", "攻略"}, // i18n-keep
			Views:       15234,
			Likes:       892,
			IsPublished: true,
			CreatedAt:   "2024-01-15T10:30:00Z",
			UpdatedAt:   "2024-01-20T14:20:00Z",
		},
		{
			Id:          2,
			GameId:      "game-valorant",
			GameTitle:   "Valorant",
			Title:       "瓦罗兰特枪法训练完全指南",                         // i18n-keep
			Content:     "想要提升你的枪法吗？本指南包含了详细的准星设置、练习方法和实战技巧...", // i18n-keep
			Summary:     "从基础到进阶的枪法训练方法",                        // i18n-keep
			CoverImage:  "https://images.tappi.dev/guide-valorant-1.jpg",
			AuthorId:    1002,
			AuthorName:  "FPS大师",                    // i18n-keep
			Tags:        []string{"技巧", "训练", "枪法"}, // i18n-keep
			Views:       23451,
			Likes:       1456,
			IsPublished: true,
			CreatedAt:   "2024-01-18T09:15:00Z",
			UpdatedAt:   "2024-01-18T09:15:00Z",
		},
	}
}
