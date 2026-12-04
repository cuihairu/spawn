package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tappi/tappi/services/game-catalog/internal/cache"
)

var ErrGameNotFound = errors.New("game not found")

// Game publish/review statuses (GP-103 submission flow). Legacy and old-caller empty values
// fall back to approved to stay visible.
const (
	GameStatusDraft    = "draft"
	GameStatusPending  = "pending"
	GameStatusApproved = "approved"
	GameStatusRejected = "rejected"
	GameStatusOffline  = "offline"
)

type Game struct {
	Id               string   `json:"id"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Genres           []string `json:"genres"`
	Platforms        []string `json:"platforms"`
	ReleaseDate      string   `json:"release_date"`
	Developer        string   `json:"developer"`
	Publisher        string   `json:"publisher"`
	Tags             []string `json:"tags"`
	Score            float64  `json:"score"`
	TrendingScore    int      `json:"trending_score"`
	CoverImage       string   `json:"cover_image"`
	Screenshots      []string `json:"screenshots"`
	VideoUrl         string   `json:"video_url"`
	Changelog        string   `json:"changelog"`
	DeveloperWebsite string   `json:"developer_website"`
	StoreLink        string   `json:"store_link"`
	DownloadUrl      string   `json:"download_url"`
	PlayUrl          string   `json:"play_url"`
	Status           string   `json:"status"`
	ReviewReason     string   `json:"review_reason"`
}

type GameFilter struct {
	Keyword  string
	Genre    string
	Platform string
	Tag      string
	Status   string
	Limit    int
	Offset   int
	Sort     string
}

// Cache parameters: in-process TTL+LRU (design decision in docs/development-guide.md
// "Database integration → Design decisions"). The 60s TTL also backstops eventual consistency
// for any missed invalidation.
const (
	defaultGameCacheTTL = 60 * time.Second
	defaultGameCacheMax = 4096
)

// GameModel game data access layer (MySQL/SQLite dual driver; table schema in CreateGamesTable).
// Get reads the in-process cache; Create invalidates through a single point; no negative caching
// (not-found/errors are not written). List/Featured/Recommend read the full set each time and
// filter/sort in the application — the catalog is on the order of hundreds of rows, and the
// sort/rotation semantics must stay identical to the original in-memory repository, so it is
// not pushed down to SQL.
type GameModel struct {
	db    *sql.DB
	cache *cache.Cache[string, Game]
}

// GameStore game repository interface: ServiceContext depends on the interface so tests can inject fault implementations.
type GameStore interface {
	List(filter GameFilter) ([]*Game, int)
	Get(id string) (*Game, error)
	Create(game *Game) (*Game, error)
	SetTags(id string, tags []string) (*Game, error)
	SetStatus(id, status, reason string) (*Game, error)
	Featured(limit int) []*Game
	Recommend(userId string, genres []string, limit int) []*Game
}

var _ GameStore = (*GameModel)(nil)

// NewGameModel creates the game model (cache enabled by default)
func NewGameModel(db *sql.DB) *GameModel {
	return &GameModel{
		db:    db,
		cache: cache.New[string, Game](defaultGameCacheTTL, defaultGameCacheMax),
	}
}

const gameColumns = "id, title, description, genres, platforms, tags, release_date, developer, publisher, score, trending_score, cover_image, screenshots, video_url, changelog, developer_website, store_link, download_url, play_url, status, review_reason"

// Migration columns (existing databases are not backfilled by CREATE TABLE IF NOT EXISTS):
// SQLite/MySQL share the same ADD COLUMN syntax.
var gameColumnDDL = map[string]string{
	"screenshots":       "screenshots VARCHAR(2048) NOT NULL DEFAULT ''",
	"video_url":         "video_url VARCHAR(512) NOT NULL DEFAULT ''",
	"changelog":         "changelog VARCHAR(4096) NOT NULL DEFAULT ''",
	"developer_website": "developer_website VARCHAR(512) NOT NULL DEFAULT ''",
	"store_link":        "store_link VARCHAR(512) NOT NULL DEFAULT ''",
	"download_url":      "download_url VARCHAR(512) NOT NULL DEFAULT ''",
	"play_url":          "play_url VARCHAR(512) NOT NULL DEFAULT ''",
	"status":            "status VARCHAR(16) NOT NULL DEFAULT 'approved'",
	"review_reason":     "review_reason VARCHAR(1024) NOT NULL DEFAULT ''",
}

// CreateGamesTable creates the games table (for development). Tries the SQLite dialect first and
// falls back to MySQL on failure (same dual-format strategy as user-service.CreateUsersTable).
func (m *GameModel) CreateGamesTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS games (
			id VARCHAR(64) PRIMARY KEY,
			title VARCHAR(256) NOT NULL,
			description VARCHAR(2048) NOT NULL,
			genres VARCHAR(1024) NOT NULL,
			platforms VARCHAR(1024) NOT NULL,
			tags VARCHAR(1024) NOT NULL,
			release_date VARCHAR(32) NOT NULL,
			developer VARCHAR(256) NOT NULL,
			publisher VARCHAR(256) NOT NULL,
			score DOUBLE NOT NULL DEFAULT 0,
			trending_score INTEGER NOT NULL DEFAULT 0,
			cover_image VARCHAR(512) NOT NULL,
			screenshots VARCHAR(2048) NOT NULL DEFAULT '',
			video_url VARCHAR(512) NOT NULL DEFAULT '',
			changelog VARCHAR(4096) NOT NULL DEFAULT '',
			developer_website VARCHAR(512) NOT NULL DEFAULT '',
			store_link VARCHAR(512) NOT NULL DEFAULT '',
			download_url VARCHAR(512) NOT NULL DEFAULT '',
			play_url VARCHAR(512) NOT NULL DEFAULT '',
			status VARCHAR(16) NOT NULL DEFAULT 'approved',
			review_reason VARCHAR(1024) NOT NULL DEFAULT ''
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS games (
				id VARCHAR(64) PRIMARY KEY,
				title VARCHAR(256) NOT NULL,
				description VARCHAR(2048) NOT NULL,
				genres VARCHAR(1024) NOT NULL,
				platforms VARCHAR(1024) NOT NULL,
				tags VARCHAR(1024) NOT NULL,
				release_date VARCHAR(32) NOT NULL,
				developer VARCHAR(256) NOT NULL,
				publisher VARCHAR(256) NOT NULL,
				score DOUBLE NOT NULL DEFAULT 0,
				trending_score INT NOT NULL DEFAULT 0,
				cover_image VARCHAR(512) NOT NULL,
				screenshots VARCHAR(2048) NOT NULL DEFAULT '',
				video_url VARCHAR(512) NOT NULL DEFAULT '',
				changelog VARCHAR(4096) NOT NULL DEFAULT '',
				developer_website VARCHAR(512) NOT NULL DEFAULT '',
				store_link VARCHAR(512) NOT NULL DEFAULT '',
				download_url VARCHAR(512) NOT NULL DEFAULT '',
				play_url VARCHAR(512) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'approved',
				review_reason VARCHAR(1024) NOT NULL DEFAULT ''
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create games table (tried both SQLite and MySQL forms): %w", err)
		}
	}

	// Existing databases are not backfilled by CREATE TABLE IF NOT EXISTS; migrate missing columns explicitly (idempotent).
	if err := m.ensureGameColumns(); err != nil {
		return err
	}

	return nil
}

// ensureGameColumns idempotent column backfill: ALTER TABLE ADD COLUMN when an existing database
// lacks a column (same syntax on SQLite/MySQL).
func (m *GameModel) ensureGameColumns() error {
	existing, err := m.tableColumns()
	if err != nil {
		return err
	}
	for col, ddl := range gameColumnDDL {
		if existing[col] {
			continue
		}
		if _, err := m.db.Exec("ALTER TABLE games ADD COLUMN " + ddl); err != nil {
			return fmt.Errorf("failed to add games table column %s: %w", col, err)
		}
	}
	return nil
}

// tableColumns reads the games table column-name set: tries SQLite PRAGMA first, falls back to
// MySQL SHOW COLUMNS on failure.
func (m *GameModel) tableColumns() (map[string]bool, error) {
	rows, err := m.db.Query("PRAGMA table_info(games)")
	if err == nil {
		defer rows.Close()
		cols := map[string]bool{}
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctype string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				return nil, fmt.Errorf("failed to read SQLite table schema: %w", err)
			}
			cols[name] = true
		}
		return cols, rows.Err()
	}

	rows, err = m.db.Query("SHOW COLUMNS FROM games")
	if err != nil {
		return nil, fmt.Errorf("failed to read table schema: %w", err)
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var field, typ, null, key, extra string
		var dflt sql.NullString
		if err := rows.Scan(&field, &typ, &null, &key, &dflt, &extra); err != nil {
			return nil, fmt.Errorf("failed to read MySQL table schema: %w", err)
		}
		cols[field] = true
	}
	return cols, rows.Err()
}

// Seed writes games from the given entries (ids kept explicitly; nil and empty-id entries
// skipped), used for embedded seed initialization and test loading.
func (m *GameModel) Seed(games []*Game) error {
	for _, game := range games {
		if game == nil || game.Id == "" {
			continue
		}
		if err := m.insertRow(game); err != nil {
			return err
		}
	}
	return nil
}

// SeedIfEmpty writes the embedded seed data when the table is empty (initializes the demo catalog on first start).
func (m *GameModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM games`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count games: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedGames())
}

func (m *GameModel) insertRow(game *Game) error {
	_, err := m.db.Exec(
		`INSERT INTO games (`+gameColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		game.Id, game.Title, game.Description,
		encodeList(game.Genres), encodeList(game.Platforms), encodeList(game.Tags),
		game.ReleaseDate, game.Developer, game.Publisher,
		game.Score, game.TrendingScore, game.CoverImage,
		encodeList(game.Screenshots), game.VideoUrl, game.Changelog,
		game.DeveloperWebsite, game.StoreLink, game.DownloadUrl, game.PlayUrl,
		normalizeGameStatus(game.Status), game.ReviewReason,
	)
	if err != nil {
		return fmt.Errorf("failed to write game: %w", err)
	}
	return nil

}

// normalizeGameStatus normalizes a game status; empty values (existing databases / old callers)
// fall back to approved to stay visible.
func normalizeGameStatus(status string) string {
	switch status {
	case GameStatusDraft, GameStatusPending, GameStatusApproved, GameStatusRejected, GameStatusOffline:
		return status
	default:
		return GameStatusApproved
	}
}

// encodeList serializes a string slice to JSON text (nil normalized to an empty array).
func encodeList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// decodeList deserializes JSON text to a string slice (empty string treated as an empty array).
func decodeList(raw string) ([]string, error) {
	if raw == "" {
		return []string{}, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("failed to parse game array field: %w", err)
	}
	return list, nil
}

// cloneGame deep-copies a Game value (slice fields copied individually to prevent aliasing).
func cloneGame(g Game) Game {
	g.Genres = append([]string(nil), g.Genres...)
	g.Platforms = append([]string(nil), g.Platforms...)
	g.Tags = append([]string(nil), g.Tags...)
	g.Screenshots = append([]string(nil), g.Screenshots...)
	return g
}

func gameKeyID(id string) string { return "id:" + id }

// Get finds a game by id (reads the cache). Returns the ErrGameNotFound sentinel on miss.
func (m *GameModel) Get(id string) (*Game, error) {
	key := gameKeyID(id)
	if cached, ok := m.cache.Get(key); ok {
		game := cloneGame(cached) // value copy: slice fields deep-copied, caller mutations do not flow back into the cache
		return &game, nil
	}

	game := &Game{}
	var genres, platforms, tags string
	var screenshots string
	err := m.db.QueryRow(`SELECT `+gameColumns+` FROM games WHERE id = ?`, id).
		Scan(&game.Id, &game.Title, &game.Description, &genres, &platforms, &tags,
			&game.ReleaseDate, &game.Developer, &game.Publisher,
			&game.Score, &game.TrendingScore, &game.CoverImage,
			&screenshots, &game.VideoUrl, &game.Changelog,
			&game.DeveloperWebsite, &game.StoreLink, &game.DownloadUrl, &game.PlayUrl,
			&game.Status, &game.ReviewReason)

	if err == sql.ErrNoRows {
		return nil, ErrGameNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query game: %w", err)
	}

	if game.Genres, err = decodeList(genres); err != nil {
		return nil, err
	}
	if game.Platforms, err = decodeList(platforms); err != nil {
		return nil, err
	}
	if game.Tags, err = decodeList(tags); err != nil {
		return nil, err
	}
	if game.Screenshots, err = decodeList(screenshots); err != nil {
		return nil, err
	}

	m.cache.Set(key, cloneGame(*game))
	return game, nil
}

// Create creates a new game: allocates a uuid primary key and persists it, invalidating the
// new row's cache key (no negative cache, usually no key to delete; guards the same-id
// rebuild path).
func (m *GameModel) Create(game *Game) (*Game, error) {
	if game == nil {
		return nil, errors.New("game payload required")
	}

	game.Id = fmt.Sprintf("game-%s", uuid.NewString())
	if err := m.insertRow(game); err != nil {
		return nil, err
	}

	m.cache.Delete(gameKeyID(game.Id))
	return game, nil
}

// SetTags replaces a game's tags wholesale (full overwrite, idempotent): reads first to confirm
// existence, then UPDATEs and invalidates the cache. Tags are display info (e.g. "co-publishing");
// capability grants are controlled by a separate mapping table and untouched by this method.
func (m *GameModel) SetTags(id string, tags []string) (*Game, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrGameNotFound
	}
	if _, err := m.Get(id); err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []string{}
	}
	if _, err := m.db.Exec(`UPDATE games SET tags = ? WHERE id = ?`, encodeList(tags), id); err != nil {
		return nil, fmt.Errorf("failed to update game tags: %w", err)
	}
	m.cache.Delete(gameKeyID(id))
	return m.Get(id)
}

// SetStatus updates a game's publish/review status and reason (shared by submission/review/
// listing changes). Status normalization guarantees empty values fall back to approved; the
// cache is invalidated after the write, then read back.
func (m *GameModel) SetStatus(id, status, reason string) (*Game, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrGameNotFound
	}
	if _, err := m.Get(id); err != nil {
		return nil, err
	}
	status = normalizeGameStatus(status)
	if _, err := m.db.Exec(`UPDATE games SET status = ?, review_reason = ? WHERE id = ?`,
		status, reason, id); err != nil {
		return nil, fmt.Errorf("failed to update game status: %w", err)
	}
	m.cache.Delete(gameKeyID(id))
	return m.Get(id)
}

// all reads the whole catalog, ordered by id for cross-dialect determinism
// (the original in-memory repository used insertion order; tied trending scores therefore
// fall back to id order).
func (m *GameModel) all() ([]*Game, error) {
	rows, err := m.db.Query(`SELECT ` + gameColumns + ` FROM games ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("failed to list games: %w", err)
	}
	defer rows.Close()

	var games []*Game
	for rows.Next() {
		game := &Game{}
		var genres, platforms, tags, screenshots string
		if err := rows.Scan(&game.Id, &game.Title, &game.Description, &genres, &platforms, &tags,
			&game.ReleaseDate, &game.Developer, &game.Publisher,
			&game.Score, &game.TrendingScore, &game.CoverImage,
			&screenshots, &game.VideoUrl, &game.Changelog,
			&game.DeveloperWebsite, &game.StoreLink, &game.DownloadUrl, &game.PlayUrl,
			&game.Status, &game.ReviewReason); err != nil {
			return nil, fmt.Errorf("failed to scan game row: %w", err)
		}
		if game.Genres, err = decodeList(genres); err != nil {
			return nil, err
		}
		if game.Platforms, err = decodeList(platforms); err != nil {
			return nil, err
		}
		if game.Tags, err = decodeList(tags); err != nil {
			return nil, err
		}
		if game.Screenshots, err = decodeList(screenshots); err != nil {
			return nil, err
		}
		games = append(games, game)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate game rows: %w", err)
	}
	return games, nil
}

// List lists games by filter (application-side filtering + stable sort + clamped pagination).
func (m *GameModel) List(filter GameFilter) ([]*Game, int) {
	games, err := m.all()
	if err != nil {
		return nil, 0
	}

	var filtered []*Game
	for _, game := range games {
		if !matches(game, filter) {
			continue
		}
		filtered = append(filtered, game)
	}

	sortGames(filtered, filter.Sort)

	total := len(filtered)
	start := clamp(filter.Offset, 0, total)
	end := clamp(filter.Offset+filter.Limit, 0, total)
	if start > end {
		start = end
	}
	result := make([]*Game, end-start)
	copy(result, filtered[start:end])

	return result, total
}

// Featured lists trending games by trending score desc; returns everything when limit<=0 or
// out of range. Only listed (approved) games are exposed (consistent with the public catalog policy).
func (m *GameModel) Featured(limit int) []*Game {
	games, err := m.all()
	if err != nil {
		return nil
	}

	cloned := make([]*Game, 0, len(games))
	for _, game := range games {
		if game.Status == GameStatusApproved {
			cloned = append(cloned, game)
		}
	}
	sort.SliceStable(cloned, func(i, j int) bool {
		return cloned[i].TrendingScore > cloned[j].TrendingScore
	})

	if limit <= 0 || limit > len(cloned) {
		limit = len(cloned)
	}

	return cloned[:limit]
}

// Recommend rotates through a genre pool: the userId is FNV-hashed to pick the start offset,
// so the same userId gets deterministic results; falls back to the full pool when no genre
// matches; limit<=0 defaults to 5.
func (m *GameModel) Recommend(userId string, genres []string, limit int) []*Game {
	games, err := m.all()
	if err != nil {
		return nil
	}

	if limit <= 0 {
		limit = 5
	}

	var pool []*Game
	if len(genres) == 0 {
		for _, game := range games {
			if game.Status == GameStatusApproved {
				pool = append(pool, game)
			}
		}
	} else {
		for _, game := range games {
			if game.Status == GameStatusApproved && containsAny(game.Genres, genres) {
				pool = append(pool, game)
			}
		}
	}

	if len(pool) == 0 {
		pool = append(pool, games...)
	}

	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].TrendingScore == pool[j].TrendingScore {
			return pool[i].Score > pool[j].Score
		}
		return pool[i].TrendingScore > pool[j].TrendingScore
	})

	start := 0
	if userId != "" && len(pool) > 0 {
		hash := fnv.New32a()
		hash.Write([]byte(userId))
		start = int(hash.Sum32()) % len(pool)
	}

	result := make([]*Game, 0, min(limit, len(pool)))
	for i := 0; i < len(pool) && len(result) < limit; i++ {
		idx := (start + i) % len(pool)
		result = append(result, pool[idx])
	}

	return result
}

func matches(game *Game, filter GameFilter) bool {
	if filter.Keyword != "" {
		keyword := strings.ToLower(filter.Keyword)
		if !strings.Contains(strings.ToLower(game.Title), keyword) &&
			!strings.Contains(strings.ToLower(game.Description), keyword) {
			return false
		}
	}

	if filter.Genre != "" && !contains(game.Genres, filter.Genre) {
		return false
	}

	if filter.Platform != "" && !contains(game.Platforms, filter.Platform) {
		return false
	}

	if filter.Tag != "" && !contains(game.Tags, filter.Tag) {
		return false
	}

	if filter.Status != "" && game.Status != filter.Status {
		return false
	}

	return true
}

func sortGames(games []*Game, sortBy string) {
	switch strings.ToLower(sortBy) {
	case "release_date":
		sort.SliceStable(games, func(i, j int) bool {
			return games[i].ReleaseDate > games[j].ReleaseDate
		})
	default:
		sort.SliceStable(games, func(i, j int) bool {
			if games[i].TrendingScore == games[j].TrendingScore {
				return games[i].Score > games[j].Score
			}
			return games[i].TrendingScore > games[j].TrendingScore
		})
	}
}

func contains(list []string, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, item := range list {
		if strings.ToLower(item) == target {
			return true
		}
	}
	return false
}

func containsAny(values []string, targets []string) bool {
	for _, target := range targets {
		if contains(values, target) {
			return true
		}
	}
	return false
}

func clamp(value, minValue, maxValue int) int {
	return int(math.Max(float64(minValue), math.Min(float64(value), float64(maxValue))))
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func defaultSeedGames() []*Game {
	raw := []byte(defaultGameSeed)
	var games []*Game
	if err := json.Unmarshal(raw, &games); err != nil {
		panic(fmt.Sprintf("invalid embedded game seed: %v", err))
	}
	return games
}

const defaultGameSeed = `[
	{
		"id": "game-elden-ring",
		"title": "Elden Ring",
		"description": "开放世界动作 RPG，玩家探索交界地、挑战半神并修复艾尔登法环。",
		"genres": ["RPG", "Action", "Open World"],
		"platforms": ["PC", "PS5", "Xbox"],
		"release_date": "2022-02-25",
		"developer": "FromSoftware",
		"publisher": "Bandai Namco",
		"tags": ["Soulslike", "Hardcore", "Co-op"],
		"score": 9.7,
		"trending_score": 92,
		"cover_image": "https://images.tappi.dev/elden-ring.jpg"
	},
	{
		"id": "game-valorant",
		"title": "Valorant",
		"description": "战术竞技 FPS，强调精准枪法与特工技能的配合。",
		"genres": ["FPS", "Competitive"],
		"platforms": ["PC"],
		"release_date": "2020-06-02",
		"developer": "Riot Games",
		"publisher": "Riot Games",
		"tags": ["eSports", "Shooter", "5v5"],
		"score": 8.9,
		"trending_score": 84,
		"cover_image": "https://images.tappi.dev/valorant.jpg"
	},
	{
		"id": "game-ffxiv",
		"title": "Final Fantasy XIV",
		"description": "传奇 MMORPG，拥有丰富主线剧情与跨平台社交生态。",
		"genres": ["MMO", "RPG"],
		"platforms": ["PC", "PS5"],
		"release_date": "2013-08-27",
		"developer": "Square Enix",
		"publisher": "Square Enix",
		"tags": ["MMORPG", "Story Rich", "Raids"],
		"score": 9.2,
		"trending_score": 75,
		"cover_image": "https://images.tappi.dev/ffxiv.jpg"
	},
	{
		"id": "game-hades2",
		"title": "Hades II",
		"description": "roguelike 动作游戏续作，围绕时间魔法展开的新冒险。",
		"genres": ["Roguelike", "Action"],
		"platforms": ["PC"],
		"release_date": "2024-05-06",
		"developer": "Supergiant Games",
		"publisher": "Supergiant Games",
		"tags": ["Indie", "Fast-paced", "Singleplayer"],
		"score": 9.1,
		"trending_score": 90,
		"cover_image": "https://images.tappi.dev/hades-2.jpg"
	},
	{
		"id": "game-zelda-totk",
		"title": "The Legend of Zelda: Tears of the Kingdom",
		"description": "塞尔达旷野之息的正统续作，广阔天空与地下探索交织。",
		"genres": ["Adventure", "Open World"],
		"platforms": ["Switch"],
		"release_date": "2023-05-12",
		"developer": "Nintendo",
		"publisher": "Nintendo",
		"tags": ["Story Rich", "Puzzle", "Exploration"],
		"score": 9.8,
		"trending_score": 95,
		"cover_image": "https://images.tappi.dev/zelda-totk.jpg"
	},
	{
		"id": "game-pubg",
		"title": "PUBG: Battlegrounds",
		"description": "大逃杀射击游戏鼻祖，强调真实枪械手感和战术配合。",
		"genres": ["Battle Royale", "Shooter"],
		"platforms": ["PC", "PS5", "Xbox", "Mobile"],
		"release_date": "2017-12-20",
		"developer": "KRAFTON",
		"publisher": "KRAFTON",
		"tags": ["Survival", "Competitive", "Teamplay"],
		"score": 8.1,
		"trending_score": 70,
		"cover_image": "https://images.tappi.dev/pubg.jpg"
	},
	{
		"id": "game-genshin",
		"title": "Genshin Impact",
		"description": "开放世界冒险 RPG，注重角色收集与四元素战斗系统。",
		"genres": ["RPG", "Adventure"],
		"platforms": ["PC", "PS5", "Mobile"],
		"release_date": "2020-09-28",
		"developer": "Cognosphere",
		"publisher": "miHoYo",
		"tags": ["Gacha", "Anime", "Co-op"],
		"score": 8.7,
		"trending_score": 80,
		"cover_image": "https://images.tappi.dev/genshin.jpg"
	},
	{
		"id": "game-apex",
		"title": "Apex Legends",
		"description": "快节奏英雄射击，三人小队在冰冷战场中争夺冠军。",
		"genres": ["Battle Royale", "Shooter"],
		"platforms": ["PC", "PS5", "Xbox", "Switch"],
		"release_date": "2019-02-04",
		"developer": "Respawn Entertainment",
		"publisher": "EA",
		"tags": ["Hero Shooter", "Teamplay", "eSports"],
		"score": 8.8,
		"trending_score": 78,
		"cover_image": "https://images.tappi.dev/apex-legends.jpg"
	}
]` // i18n-keep
