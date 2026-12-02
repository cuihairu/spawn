package model

// DESIGN-001 design-perspective game breakdown library: one structured breakdown per game (core loop/progression/economy/
// combat/character growth/social/monetization/fairness/worth-copying/pitfalls), grouped by category (side-by-side comparison of similar games),
// with a separate discussion comment table. Kept separate from posts/topics: breakdowns are long-form documents, editable by their author,
// with the featured slot owned by moderation admins.

import (
	"database/sql"
	"fmt"
	"time"
)

// DesignCategories is the category whitelist: category pages enumerate from it, unknown categories are rejected
// (free-text categories would fragment the aggregation pages).
var DesignCategories = []string{"MMORPG", "MOBA", "SLG", "卡牌", "放置"} // i18n-keep

// ValidDesignCategory validates a category (used on create/update).
func ValidDesignCategory(c string) bool {
	for _, v := range DesignCategories {
		if v == c {
			return true
		}
	}
	return false
}

// DesignBreakdown is one game breakdown. Structured fields map one-to-one onto the breakdown template (plain text per section,
// the client renders sections by title); Sources records public references, no invented internal numbers.
type DesignBreakdown struct {
	Id            int64  `json:"id"`
	GameTitle     string `json:"game_title"`
	Category      string `json:"category"`
	Summary       string `json:"summary"`
	CoreLoop      string `json:"core_loop"`
	Progression   string `json:"progression"`
	Economy       string `json:"economy"`
	Combat        string `json:"combat"`
	GrowthLines   string `json:"growth_lines"`
	Social        string `json:"social"`
	Monetization  string `json:"monetization"`
	Fairness      string `json:"fairness"`
	WorthStealing string `json:"worth_stealing"`
	Pitfalls      string `json:"pitfalls"`
	Sources       string `json:"sources"`
	AuthorId      int64  `json:"author_id"`
	AuthorName    string `json:"author_name"`
	Featured      bool   `json:"featured"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// DesignComment is a breakdown discussion comment (single level, same rules as post comments).
type DesignComment struct {
	Id          int64  `json:"id"`
	BreakdownId int64  `json:"breakdown_id"`
	AuthorId    int64  `json:"author_id"`
	AuthorName  string `json:"author_name"`
	Content     string `json:"content"`
	CreatedAt   string `json:"created_at"`
}

// DesignCategoryRow is a category aggregation row (category page entry).
type DesignCategoryRow struct {
	Category string `json:"category"`
	Count    int64  `json:"count"`
}

const designColumns = `id, game_title, category, summary, core_loop, progression, economy, combat,
	growth_lines, social, monetization, fairness, worth_stealing, pitfalls, sources,
	author_id, author_name, featured, created_at, updated_at`

// DesignStore is the breakdown domain repository interface.
type DesignStore interface {
	CreateBreakdownsTable() error
	SeedIfEmpty() error
	Create(b *DesignBreakdown) (int64, error)
	Update(id, authorId int64, b *DesignBreakdown) error
	Get(id int64) (*DesignBreakdown, error)
	List(category string, featured bool, limit, offset int64) ([]*DesignBreakdown, int64, error)
	Categories() ([]DesignCategoryRow, error)
	SetFeatured(id int64, featured bool) error
	AddComment(c *DesignComment) (int64, error)
	ListComments(breakdownId int64, limit, offset int64) ([]*DesignComment, error)
	DeleteComment(id, authorId int64) error
}

type DesignModel struct {
	db *sql.DB
}

// NewDesignModel builds the breakdown domain model.
func NewDesignModel(db *sql.DB) *DesignModel {
	return &DesignModel{db: db}
}

// CreateBreakdownsTable creates the breakdown and discussion tables (dual dialect, idempotent).
func (m *DesignModel) CreateBreakdownsTable() error {
	for _, q := range []string{
		`
		CREATE TABLE IF NOT EXISTS design_breakdowns (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			game_title VARCHAR(64) NOT NULL,
			category VARCHAR(32) NOT NULL,
			summary TEXT NOT NULL DEFAULT '',
			core_loop TEXT NOT NULL DEFAULT '',
			progression TEXT NOT NULL DEFAULT '',
			economy TEXT NOT NULL DEFAULT '',
			combat TEXT NOT NULL DEFAULT '',
			growth_lines TEXT NOT NULL DEFAULT '',
			social TEXT NOT NULL DEFAULT '',
			monetization TEXT NOT NULL DEFAULT '',
			fairness TEXT NOT NULL DEFAULT '',
			worth_stealing TEXT NOT NULL DEFAULT '',
			pitfalls TEXT NOT NULL DEFAULT '',
			sources TEXT NOT NULL DEFAULT '',
			author_id INTEGER NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL DEFAULT '',
			featured INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL
		)
		`,
		`
		CREATE TABLE IF NOT EXISTS design_breakdown_comments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			breakdown_id INTEGER NOT NULL,
			author_id INTEGER NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			created_at VARCHAR(32) NOT NULL
		)
		`,
		`CREATE INDEX IF NOT EXISTS idx_design_breakdowns_cat ON design_breakdowns (category, id)`,
		`CREATE INDEX IF NOT EXISTS idx_design_comments_bd ON design_breakdown_comments (breakdown_id, id)`,
	} {
		if _, err := m.db.Exec(q); err != nil {
			// MySQL dialect fallback (AUTO_INCREMENT primary key + ENGINE clause)
			if !m.createMySQLDesignTables() {
				return fmt.Errorf("create breakdown tables failed (tried SQLite and MySQL layouts): %w", err)
			}
			return nil
		}
	}
	return nil
}

// createMySQLDesignTables creates the MySQL-side tables (returns true on success; any failure returns false so the
// caller can keep the SQLite error).
func (m *DesignModel) createMySQLDesignTables() bool {
	queries := []string{
		`
		CREATE TABLE IF NOT EXISTS design_breakdowns (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			game_title VARCHAR(64) NOT NULL,
			category VARCHAR(32) NOT NULL,
			summary TEXT,
			core_loop TEXT,
			progression TEXT,
			economy TEXT,
			combat TEXT,
			growth_lines TEXT,
			social TEXT,
			monetization TEXT,
			fairness TEXT,
			worth_stealing TEXT,
			pitfalls TEXT,
			sources TEXT,
			author_id BIGINT NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL DEFAULT '',
			featured TINYINT NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL,
			updated_at VARCHAR(32) NOT NULL,
			KEY idx_design_breakdowns_cat (category, id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`,
		`
		CREATE TABLE IF NOT EXISTS design_breakdown_comments (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			breakdown_id BIGINT NOT NULL,
			author_id BIGINT NOT NULL DEFAULT 0,
			author_name VARCHAR(64) NOT NULL DEFAULT '',
			content TEXT,
			created_at VARCHAR(32) NOT NULL,
			KEY idx_design_comments_bd (breakdown_id, id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`,
	}
	for _, q := range queries {
		if _, err := m.db.Exec(q); err != nil {
			return false
		}
	}
	return true
}

func designFields(b *DesignBreakdown) []any {
	return []any{b.GameTitle, b.Category, b.Summary, b.CoreLoop, b.Progression,
		b.Economy, b.Combat, b.GrowthLines, b.Social, b.Monetization,
		b.Fairness, b.WorthStealing, b.Pitfalls, b.Sources,
		b.AuthorId, b.AuthorName}
}

func scanDesignRow(row *sql.Row) (*DesignBreakdown, error) {
	b := &DesignBreakdown{}
	err := row.Scan(&b.Id, &b.GameTitle, &b.Category, &b.Summary, &b.CoreLoop,
		&b.Progression, &b.Economy, &b.Combat, &b.GrowthLines, &b.Social,
		&b.Monetization, &b.Fairness, &b.WorthStealing, &b.Pitfalls, &b.Sources,
		&b.AuthorId, &b.AuthorName, &b.Featured, &b.CreatedAt, &b.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrDesignNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query breakdown failed: %w", err)
	}
	return b, nil
}

// Create inserts a new breakdown (any logged-in user may publish; timestamps are set server-side).
func (m *DesignModel) Create(b *DesignBreakdown) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	b.CreatedAt, b.UpdatedAt = now, now
	res, err := m.db.Exec(
		`INSERT INTO design_breakdowns (game_title, category, summary, core_loop, progression,
			economy, combat, growth_lines, social, monetization, fairness, worth_stealing,
			pitfalls, sources, author_id, author_name, featured, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		append(designFields(b), b.CreatedAt, b.UpdatedAt)...,
	)
	if err != nil {
		return 0, fmt.Errorf("write breakdown failed: %w", err)
	}
	return res.LastInsertId()
}

// Update is the author's full-overwrite edit (author only; refreshes timestamps; featured is not set through this path).
func (m *DesignModel) Update(id, authorId int64, b *DesignBreakdown) error {
	res, err := m.db.Exec(
		`UPDATE design_breakdowns SET game_title=?, category=?, summary=?, core_loop=?, progression=?,
		 economy=?, combat=?, growth_lines=?, social=?, monetization=?, fairness=?, worth_stealing=?,
		 pitfalls=?, sources=?, updated_at=? WHERE id=? AND author_id=?`,
		b.GameTitle, b.Category, b.Summary, b.CoreLoop, b.Progression,
		b.Economy, b.Combat, b.GrowthLines, b.Social, b.Monetization,
		b.Fairness, b.WorthStealing, b.Pitfalls, b.Sources,
		time.Now().UTC().Format(time.RFC3339), id, authorId,
	)
	if err != nil {
		return fmt.Errorf("update breakdown failed: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDesignNotFound // not distinguishing "missing" from "not the author", to avoid leaking editability
	}
	return nil
}

// Get returns one breakdown (public read, including non-featured).
func (m *DesignModel) Get(id int64) (*DesignBreakdown, error) {
	row := m.db.QueryRow(`SELECT `+designColumns+` FROM design_breakdowns WHERE id = ?`, id)
	return scanDesignRow(row)
}

// List backs the category page / featured list (empty category = all; featured=true shows only featured).
// Returns rows ordered by updated_at descending + total.
func (m *DesignModel) List(category string, featured bool, limit, offset int64) ([]*DesignBreakdown, int64, error) {
	where := ` WHERE 1=1`
	args := []any{}
	if category != "" {
		where += ` AND category = ?`
		args = append(args, category)
	}
	if featured {
		where += ` AND featured = 1`
	}
	var total int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM design_breakdowns`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count breakdowns failed: %w", err)
	}
	q := `SELECT ` + designColumns + ` FROM design_breakdowns` + where +
		` ORDER BY featured DESC, updated_at DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := m.db.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query breakdown list failed: %w", err)
	}
	defer rows.Close()
	out := []*DesignBreakdown{}
	for rows.Next() {
		b := &DesignBreakdown{}
		if err := rows.Scan(&b.Id, &b.GameTitle, &b.Category, &b.Summary, &b.CoreLoop,
			&b.Progression, &b.Economy, &b.Combat, &b.GrowthLines, &b.Social,
			&b.Monetization, &b.Fairness, &b.WorthStealing, &b.Pitfalls, &b.Sources,
			&b.AuthorId, &b.AuthorName, &b.Featured, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}

// Categories returns category aggregation rows (category page entry; whitelist order preserved, zero-count categories included).
func (m *DesignModel) Categories() ([]DesignCategoryRow, error) {
	rows, err := m.db.Query(
		`SELECT category, COUNT(*) FROM design_breakdowns GROUP BY category`)
	if err != nil {
		return nil, fmt.Errorf("aggregate categories failed: %w", err)
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var c string
		var n int64
		if err := rows.Scan(&c, &n); err != nil {
			return nil, err
		}
		counts[c] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]DesignCategoryRow, 0, len(DesignCategories))
	for _, c := range DesignCategories {
		out = append(out, DesignCategoryRow{Category: c, Count: counts[c]})
	}
	return out, nil
}

// SetFeatured is the featured slot (moderation admins only, idempotent).
func (m *DesignModel) SetFeatured(id int64, featured bool) error {
	res, err := m.db.Exec(`UPDATE design_breakdowns SET featured = ?, updated_at = ? WHERE id = ?`,
		featured, time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return fmt.Errorf("set featured failed: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDesignNotFound
	}
	return nil
}

// AddComment posts a discussion comment.
func (m *DesignModel) AddComment(c *DesignComment) (int64, error) {
	res, err := m.db.Exec(
		`INSERT INTO design_breakdown_comments (breakdown_id, author_id, author_name, content, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		c.BreakdownId, c.AuthorId, c.AuthorName, c.Content,
		time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return 0, fmt.Errorf("write breakdown comment failed: %w", err)
	}
	return res.LastInsertId()
}

// ListComments lists discussion comments (ascending id, conversational reading order).
func (m *DesignModel) ListComments(breakdownId int64, limit, offset int64) ([]*DesignComment, error) {
	rows, err := m.db.Query(
		`SELECT id, breakdown_id, author_id, author_name, content, created_at
		 FROM design_breakdown_comments WHERE breakdown_id = ? ORDER BY id ASC LIMIT ? OFFSET ?`,
		breakdownId, limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("query breakdown comments failed: %w", err)
	}
	defer rows.Close()
	out := []*DesignComment{}
	for rows.Next() {
		c := &DesignComment{}
		if err := rows.Scan(&c.Id, &c.BreakdownId, &c.AuthorId, &c.AuthorName, &c.Content, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteComment deletes one's own comment (author only; other people's read as not found).
func (m *DesignModel) DeleteComment(id, authorId int64) error {
	res, err := m.db.Exec(
		`DELETE FROM design_breakdown_comments WHERE id = ? AND author_id = ?`, id, authorId)
	if err != nil {
		return fmt.Errorf("delete breakdown comment failed: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDesignCommentNotFound
	}
	return nil
}
