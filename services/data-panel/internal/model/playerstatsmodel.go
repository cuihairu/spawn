package model

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/tappi/tappi/services/data-panel/internal/cache"
	"github.com/tappi/tappi/services/data-panel/internal/types"
)

// Cache parameters: in-process TTL+LRU (same as the community model layer, see
// docs/development-guide.md "Database integration → design decisions").
const (
	defaultStatCacheTTL = 60 * time.Second
	defaultStatCacheMax = 4096
)

// PlayerStatsModel is the player stats data access layer (MySQL/SQLite dual driver, table schema
// in CreateTable). Ingestion is a monotonic incremental accumulation (single-statement upsert
// col=col+delta, concurrency-safe, never regresses); GetGame reads the in-process cache (value
// copy isolation), the write path invalidates uniformly; summaries/lists go through aggregate
// queries without caching. Single-instance deployment + SQLite multi-connection isolation:
// connection pool clamped to 1.
type PlayerStatsModel struct {
	db    *sql.DB
	cache *cache.Cache[string, types.PlayerStat]
}

// PlayerStatsStore is the player stats store interface: the ServiceContext depends on the
// interface so tests can inject fault implementations.
type PlayerStatsStore interface {
	Record(userId int64, req *types.RecordStatReq) (*types.PlayerStat, error)
	Summary(userId int64) (*types.StatSummary, error)
	ListGames(userId, limit, offset int64) ([]types.PlayerStat, int64, error)
	GetGame(userId int64, gameId string) (*types.PlayerStat, error)
	CreateTable() error
	SeedIfEmpty() error
}

var _ PlayerStatsStore = (*PlayerStatsModel)(nil)

// NewPlayerStatsModel creates the player stats model (cache enabled by default; connection pool
// clamped to 1).
func NewPlayerStatsModel(db *sql.DB) *PlayerStatsModel {
	db.SetMaxOpenConns(1)
	return &PlayerStatsModel{
		db:    db,
		cache: cache.New[string, types.PlayerStat](defaultStatCacheTTL, defaultStatCacheMax),
	}
}

const statColumns = "user_id, game_id, game_title, matches, wins, kills, deaths, assists, score, rank_points, last_played_at, created_at, updated_at"

// CreateTable creates the player stats table (for development). Try the SQLite dialect first,
// fall back to MySQL on failure (the same dual-format strategy as user-service/community
// CreateXxxTable).
func (m *PlayerStatsModel) CreateTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS player_stats (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			game_id VARCHAR(64) NOT NULL,
			game_title VARCHAR(128) NOT NULL DEFAULT '',
			matches INTEGER NOT NULL DEFAULT 0,
			wins INTEGER NOT NULL DEFAULT 0,
			kills INTEGER NOT NULL DEFAULT 0,
			deaths INTEGER NOT NULL DEFAULT 0,
			assists INTEGER NOT NULL DEFAULT 0,
			score INTEGER NOT NULL DEFAULT 0,
			rank_points INTEGER NOT NULL DEFAULT 0,
			last_played_at VARCHAR(32) NOT NULL DEFAULT '',
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL,
			UNIQUE (user_id, game_id)
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS player_stats (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				user_id BIGINT NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				game_title VARCHAR(128) NOT NULL DEFAULT '',
				matches INT NOT NULL DEFAULT 0,
				wins INT NOT NULL DEFAULT 0,
				kills INT NOT NULL DEFAULT 0,
				deaths INT NOT NULL DEFAULT 0,
				assists INT NOT NULL DEFAULT 0,
				score INT NOT NULL DEFAULT 0,
				rank_points INT NOT NULL DEFAULT 0,
				last_played_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_user_game (user_id, game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create player stats table (tried both SQLite and MySQL forms): %w", err)
		}
	}

	return nil
}

// Seed writes player stats for the given rows (demo data and test loading), reused by SeedIfEmpty.
func (m *PlayerStatsModel) Seed(rows []*seedStatRow) error {
	now := time.Now().UTC().Format(time.RFC3339)
	for _, row := range rows {
		if row == nil {
			continue
		}
		if _, err := m.db.Exec(
			`INSERT INTO player_stats (`+statColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			row.UserId, row.GameId, row.GameTitle,
			row.Matches, row.Wins, row.Kills, row.Deaths, row.Assists,
			row.Score, row.RankPoints, row.LastPlayedAt, now, now,
		); err != nil {
			return fmt.Errorf("failed to write player stats seed: %w", err)
		}
	}
	return nil
}

// seedStatRow is a seed row (id is not exposed, ownership is fixed to the demo user).
type seedStatRow struct {
	UserId       int64
	GameId       string
	GameTitle    string
	Matches      int64
	Wins         int64
	Kills        int64
	Deaths       int64
	Assists      int64
	Score        int64
	RankPoints   int64
	LastPlayedAt string
}

// SeedIfEmpty writes the embedded demo player stats when the table is empty (first-start
// initialization of the panel demo data).
func (m *PlayerStatsModel) SeedIfEmpty() error {
	var count int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM player_stats`).Scan(&count); err != nil {
		return fmt.Errorf("failed to count player stats rows: %w", err)
	}
	if count > 0 {
		return nil
	}
	return m.Seed(defaultSeedStats())
}

func defaultSeedStats() []*seedStatRow {
	raw := []byte(defaultStatSeed)
	var rows []*seedStatRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		panic(fmt.Sprintf("invalid embedded stat seed: %v", err))
	}
	return rows
}

const defaultStatSeed = `[
	{
		"UserId": 1001, "GameId": "game-elden-ring", "GameTitle": "Elden Ring",
		"Matches": 42, "Wins": 25, "Kills": 310, "Deaths": 180, "Assists": 95,
		"Score": 12040, "RankPoints": 860, "LastPlayedAt": "2026-10-01T08:00:00Z"
	},
	{
		"UserId": 1001, "GameId": "game-valorant", "GameTitle": "Valorant",
		"Matches": 87, "Wins": 44, "Kills": 620, "Deaths": 510, "Assists": 240,
		"Score": 18900, "RankPoints": 1120, "LastPlayedAt": "2026-10-05T21:30:00Z"
	},
	{
		"UserId": 1002, "GameId": "game-apex", "GameTitle": "Apex Legends",
		"Matches": 66, "Wins": 9, "Kills": 340, "Deaths": 572, "Assists": 130,
		"Score": 9800, "RankPoints": 480, "LastPlayedAt": "2026-10-06T13:05:00Z"
	}
]`

// statKey is the cache key: located by (user_id, game_id).
func statKey(userId int64, gameId string) string {
	return fmt.Sprintf("user:%d:game:%s", userId, gameId)
}

// Record monotonic incremental ingestion: single-statement upsert, col = col + delta; a
// non-empty game_title overwrites, an empty value preserves the existing one; last_played_at
// advances to the maximum (RFC3339 same-format string lexicographic order matches chronological
// order). Returns the complete accumulated row after the update.
func (m *PlayerStatsModel) Record(userId int64, req *types.RecordStatReq) (*types.PlayerStat, error) {
	playedAt := req.PlayedAt
	if playedAt == "" {
		playedAt = time.Now().UTC().Format(time.RFC3339)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	// SQLite dialect (ON CONFLICT); on failure fall back to MySQL (ON DUPLICATE KEY), the
	// same try-then-fallback as the dual-format table creation.
	query := `
		INSERT INTO player_stats (` + statColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, game_id) DO UPDATE SET
			game_title = CASE WHEN excluded.game_title != '' THEN excluded.game_title ELSE player_stats.game_title END,
			matches = matches + excluded.matches,
			wins = wins + excluded.wins,
			kills = kills + excluded.kills,
			deaths = deaths + excluded.deaths,
			assists = assists + excluded.assists,
			score = score + excluded.score,
			rank_points = rank_points + excluded.rank_points,
			last_played_at = CASE WHEN excluded.last_played_at > player_stats.last_played_at THEN excluded.last_played_at ELSE player_stats.last_played_at END,
			updated_at = excluded.updated_at
	`
	args := []any{
		userId, req.GameId, req.GameTitle,
		req.Matches, req.Wins, req.Kills, req.Deaths, req.Assists,
		req.Score, req.RankPoints, playedAt, now, now,
	}

	if _, err := m.db.Exec(query, args...); err != nil {
		query = `
			INSERT INTO player_stats (` + statColumns + `)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
				game_title = IF(VALUES(game_title) != '', VALUES(game_title), game_title),
				matches = matches + VALUES(matches),
				wins = wins + VALUES(wins),
				kills = kills + VALUES(kills),
				deaths = deaths + VALUES(deaths),
				assists = assists + VALUES(assists),
				score = score + VALUES(score),
				rank_points = rank_points + VALUES(rank_points),
				last_played_at = IF(VALUES(last_played_at) > last_played_at, VALUES(last_played_at), last_played_at),
				updated_at = VALUES(updated_at)
		`
		if _, err := m.db.Exec(query, args...); err != nil {
			return nil, fmt.Errorf("failed to write player stats: %w", err)
		}
	}

	// Invalidate the cache key after writing, then read back the complete accumulated view
	m.cache.Delete(statKey(userId, req.GameId))
	return m.GetGame(userId, req.GameId)
}

// Summary cross-game aggregation (a single aggregate query pushed down to SQL; no player stats
// returns an all-zero summary rather than 404).
func (m *PlayerStatsModel) Summary(userId int64) (*types.StatSummary, error) {
	var (
		totalMatches, totalWins, totalKills, totalDeaths, totalAssists, totalScore, totalRank, gameCount sql.NullInt64
		lastPlayed                                                                                       sql.NullString
	)
	err := m.db.QueryRow(
		`SELECT COUNT(*), SUM(matches), SUM(wins), SUM(kills), SUM(deaths), SUM(assists),
			SUM(score), SUM(rank_points), MAX(last_played_at)
		FROM player_stats WHERE user_id = ?`, userId,
	).Scan(&gameCount, &totalMatches, &totalWins, &totalKills, &totalDeaths, &totalAssists,
		&totalScore, &totalRank, &lastPlayed)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate player stats: %w", err)
	}

	return &types.StatSummary{
		UserId:          userId,
		TotalMatches:    totalMatches.Int64,
		TotalWins:       totalWins.Int64,
		WinRate:         ratio(totalWins.Int64, totalMatches.Int64),
		TotalKills:      totalKills.Int64,
		TotalDeaths:     totalDeaths.Int64,
		TotalAssists:    totalAssists.Int64,
		Kd:              ratio(totalKills.Int64, totalDeaths.Int64),
		TotalScore:      totalScore.Int64,
		TotalRankPoints: totalRank.Int64,
		GameCount:       gameCount.Int64,
		LastPlayedAt:    lastPlayed.String,
	}, nil
}

// ListGames lists player stats details by user: matches descending, game_id ascending to break
// ties, pagination pushed down to SQL.
func (m *PlayerStatsModel) ListGames(userId, limit, offset int64) ([]types.PlayerStat, int64, error) {
	var total int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM player_stats WHERE user_id = ?`, userId).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count player stats games: %w", err)
	}

	rows, err := m.db.Query(
		`SELECT game_id, game_title, matches, wins, kills, deaths, assists, score, rank_points, last_played_at, created_at, updated_at
		FROM player_stats WHERE user_id = ? ORDER BY matches DESC, game_id ASC LIMIT ? OFFSET ?`,
		userId, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query player stats list: %w", err)
	}
	defer rows.Close()

	games := make([]types.PlayerStat, 0)
	for rows.Next() {
		stat, scanErr := scanStat(rows.Scan)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		games = append(games, *stat)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate player stats rows: %w", err)
	}
	return games, total, nil
}

// GetGame looks up a single row by (user_id, game_id); reads the cache (value copy), returns
// ErrStatNotFound on a miss.
func (m *PlayerStatsModel) GetGame(userId int64, gameId string) (*types.PlayerStat, error) {
	key := statKey(userId, gameId)
	if cached, ok := m.cache.Get(key); ok {
		stat := cached // value-type copy: changes made by the caller are not written back to the cache
		return &stat, nil
	}

	row := m.db.QueryRow(
		`SELECT game_id, game_title, matches, wins, kills, deaths, assists, score, rank_points, last_played_at, created_at, updated_at
		FROM player_stats WHERE user_id = ? AND game_id = ?`,
		userId, gameId,
	)
	stat, err := scanStat(row.Scan)
	if err == sql.ErrNoRows {
		return nil, ErrStatNotFound
	}
	if err != nil {
		return nil, err
	}

	m.cache.Set(key, *stat)
	return stat, nil
}

// scanStat is the unified row mapping entry point (win_rate/kd computed on the read side, 4
// decimal places).
func scanStat(scan func(dest ...any) error) (*types.PlayerStat, error) {
	var s types.PlayerStat
	if err := scan(&s.GameId, &s.GameTitle, &s.Matches, &s.Wins, &s.Kills, &s.Deaths,
		&s.Assists, &s.Score, &s.RankPoints, &s.LastPlayedAt, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.WinRate = ratio(s.Wins, s.Matches)
	s.Kd = ratio(s.Kills, s.Deaths)
	return &s, nil
}

// ratio computes a ratio (returns 0 when the denominator is zero), truncated to 4 decimal places.
func ratio(numerator, denominator int64) float64 {
	if denominator <= 0 {
		return 0
	}
	return math.Round(float64(numerator)/float64(denominator)*10000) / 10000
}
