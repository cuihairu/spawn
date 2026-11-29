package model

import (
	"database/sql"
	"fmt"
	"time"
)

// GuideFavorite user-guide favorite relation (PK (user_id, guide_id) gives
// natural idempotent dedup).
type GuideFavorite struct {
	UserId    int64  `json:"user_id"`
	GuideId   int64  `json:"guide_id"`
	CreatedAt string `json:"created_at"`
}

// FavoriteStore guide favorite repository interface: ServiceContext depends
// on the interface so tests can inject implementations.
type FavoriteStore interface {
	Add(userId, guideId int64) error
	Remove(userId, guideId int64) error
	Exists(userId, guideId int64) (bool, error)
	CountByGuide(guideId int64) (int64, error)
	ListByUser(userId int64, limit, offset int) ([]*Guide, int, error)
}

var _ FavoriteStore = (*FavoriteModel)(nil)

type FavoriteModel struct {
	db *sql.DB
}

// NewFavoriteModel creates the favorite model (pool clamped to 1, same as
// GuideModel).
func NewFavoriteModel(db *sql.DB) *FavoriteModel {
	db.SetMaxOpenConns(1)
	return &FavoriteModel{db: db}
}

// CreateFavoritesTable creates the favorites table. Tries the SQLite dialect
// first, falls back to MySQL on failure (same dual-format strategy as
// CreateGuidesTable).
func (m *FavoriteModel) CreateFavoritesTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS guide_favorites (
			user_id INTEGER NOT NULL,
			guide_id INTEGER NOT NULL,
			created_at VARCHAR(32) NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, guide_id)
		)
	`

	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS guide_favorites (
				user_id BIGINT NOT NULL,
				guide_id BIGINT NOT NULL,
				created_at VARCHAR(32) NOT NULL DEFAULT '',
				PRIMARY KEY (user_id, guide_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("create favorites table failed (tried SQLite and MySQL formats): %w", err)
		}
	}

	return nil
}

// Add favorites a guide: PK dedup, repeat favorites are silently idempotent.
func (m *FavoriteModel) Add(userId, guideId int64) error {
	now := time.Now().Format(time.RFC3339)
	if _, err := m.db.Exec(
		`INSERT OR IGNORE INTO guide_favorites (user_id, guide_id, created_at) VALUES (?, ?, ?)`,
		userId, guideId, now,
	); err != nil {
		// SQLite dialect failed; fall back to MySQL (INSERT IGNORE, same semantics)
		if _, err := m.db.Exec(
			`INSERT IGNORE INTO guide_favorites (user_id, guide_id, created_at) VALUES (?, ?, ?)`,
			userId, guideId, now,
		); err != nil {
			return fmt.Errorf("favorite guide failed: %w", err)
		}
	}
	return nil
}

// Remove unfavorites: deleting a nonexistent favorite is also a success
// (idempotent).
func (m *FavoriteModel) Remove(userId, guideId int64) error {
	if _, err := m.db.Exec(
		`DELETE FROM guide_favorites WHERE user_id = ? AND guide_id = ?`,
		userId, guideId,
	); err != nil {
		return fmt.Errorf("unfavorite failed: %w", err)
	}
	return nil
}

func (m *FavoriteModel) Exists(userId, guideId int64) (bool, error) {
	var count int64
	if err := m.db.QueryRow(
		`SELECT COUNT(1) FROM guide_favorites WHERE user_id = ? AND guide_id = ?`,
		userId, guideId,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("query favorite status failed: %w", err)
	}
	return count > 0, nil
}

func (m *FavoriteModel) CountByGuide(guideId int64) (int64, error) {
	var count int64
	if err := m.db.QueryRow(
		`SELECT COUNT(1) FROM guide_favorites WHERE guide_id = ?`,
		guideId,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count favorites failed: %w", err)
	}
	return count, nil
}

// favoriteGuideColumns mirrors guideColumns' column order but qualifies the
// alias g — both tables have created_at, so bare names are ambiguous under
// a JOIN.
const favoriteGuideColumns = "g.id, g.game_id, g.game_title, g.title, g.content, g.format, g.summary, " +
	"g.cover_image, g.author_id, g.author_name, g.tags, g.views, g.likes, g.is_published, g.created_at, g.updated_at"

// ListByUser lists a user's favorited guides newest-to-oldest by favorite
// time, with total count.
func (m *FavoriteModel) ListByUser(userId int64, limit, offset int) ([]*Guide, int, error) {
	var total int
	if err := m.db.QueryRow(
		`SELECT COUNT(1) FROM guide_favorites WHERE user_id = ?`,
		userId,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count total favorites failed: %w", err)
	}

	rows, err := m.db.Query(
		`SELECT `+favoriteGuideColumns+` FROM guide_favorites f
		 JOIN guides g ON f.guide_id = g.id
		 WHERE f.user_id = ?
		 ORDER BY f.created_at DESC, f.guide_id DESC
		 LIMIT ? OFFSET ?`,
		userId, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("query favorite list failed: %w", err)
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
			return nil, 0, fmt.Errorf("scan favorite row failed: %w", err)
		}
		if guide.Tags, err = decodeStringList(tags); err != nil {
			return nil, 0, err
		}
		guide.IsPublished = published != 0
		guides = append(guides, guide)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate favorite rows failed: %w", err)
	}
	return guides, total, nil
}
