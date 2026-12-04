package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/tappi/tappi/services/user-service/internal/cache"
)

// User is the user model.
type User struct {
	Id       int64          `json:"id"`
	Username string         `json:"username"`
	Email    string         `json:"email"`
	Password string         `json:"-"` // never returned in JSON
	Nickname sql.NullString `json:"nickname"`
	// PromoChannel GP-403 registration attribution channel (single-level
	// channel code, from promo click resolution); empty = organic traffic.
	// Persisted at registration and carried on login fact events to support
	// first-active channel attribution. The column is nullable (NULL on
	// legacy/unattributed rows) and normalized to the empty string on read;
	// see the NullString scan in FindOne.
	PromoChannel string    `json:"promo_channel,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Cache parameters: in-process TTL+LRU (design rationale in
// docs/development-guide.md "Database integration → Design decisions").
// The 60s TTL also bounds eventual consistency against any missed
// invalidation.
const (
	defaultUserCacheTTL = 60 * time.Second
	defaultUserCacheMax = 4096
)

// UserModel is the user data access layer.
// FindOne/FindByUsername/FindByEmail read through an in-process cache;
// Create/Update are the invalidation points. There is no negative caching
// (misses/errors are not cached) and CheckXxxExists always queries the
// database directly via COUNT.
type UserModel struct {
	db    *sql.DB
	cache *cache.Cache[string, User]
}

// UserStore is the user repository interface: ServiceContext depends on the
// interface so tests can inject failure implementations.
type UserStore interface {
	Create(user *User) error
	FindOne(id int64) (*User, error)
	FindByUsername(username string) (*User, error)
	FindByEmail(email string) (*User, error)
	Update(user *User) error
	// UpdatePromoChannel GP-403: persists the registration attribution
	// channel (written at register, read by login fact events to support
	// first-active channel attribution). An empty string clears attribution.
	UpdatePromoChannel(id int64, channel string) error
	CheckUsernameExists(username string) (bool, error)
	CheckEmailExists(email string) (bool, error)
}

var _ UserStore = (*UserModel)(nil)

// NewUserModel creates the user model (cache enabled by default).
func NewUserModel(db *sql.DB) *UserModel {
	return &UserModel{
		db:    db,
		cache: cache.New[string, User](defaultUserCacheTTL, defaultUserCacheMax),
	}
}

// Cache keys: all three keys point to their own copy of the User value (value
// semantics, no aliasing between reads and writes).
func userKeyID(id int64) string       { return "id:" + strconv.FormatInt(id, 10) }
func userKeyUsername(u string) string { return "username:" + u }
func userKeyEmail(e string) string    { return "email:" + e }

// invalidateKeys deletes the given key combination (write-path invalidation
// point).
func (m *UserModel) invalidateKeys(keys ...string) {
	for _, k := range keys {
		m.cache.Delete(k)
	}
}

// Create creates a user.
func (m *UserModel) Create(user *User) error {
	query := `
		INSERT INTO users (username, email, password, nickname, promo_channel, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`

	now := time.Now()
	user.CreatedAt = now
	user.UpdatedAt = now

	result, err := m.db.Exec(query, user.Username, user.Email, user.Password, user.Nickname, user.PromoChannel, user.CreatedAt, user.UpdatedAt)
	if err != nil {
		return fmt.Errorf("failed to create user: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get user ID: %w", err)
	}

	user.Id = id
	// Invalidate the new row's keys (no negative cache, so normally nothing to
	// delete; guards the same-name-recreated path).
	m.invalidateKeys(userKeyID(id), userKeyUsername(user.Username), userKeyEmail(user.Email))
	return nil
}

// FindByUsername finds a user by username (cache read).
func (m *UserModel) FindByUsername(username string) (*User, error) {
	key := userKeyUsername(username)
	if cached, ok := m.cache.Get(key); ok {
		return &cached, nil
	}

	query := `
		SELECT id, username, email, password, nickname, promo_channel, created_at, updated_at
		FROM users WHERE username = ?
	`

	user := &User{}
	var promo sql.NullString // promo_channel is nullable (NULL on legacy/unattributed rows), normalized to the empty string
	err := m.db.QueryRow(query, username).Scan(
		&user.Id, &user.Username, &user.Email, &user.Password,
		&user.Nickname, &promo, &user.CreatedAt, &user.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, errors.New("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query user: %w", err)
	}

	user.PromoChannel = promo.String
	m.cache.Set(key, *user)
	return user, nil
}

// FindByEmail finds a user by email (cache read).
func (m *UserModel) FindByEmail(email string) (*User, error) {
	key := userKeyEmail(email)
	if cached, ok := m.cache.Get(key); ok {
		return &cached, nil
	}

	query := `
		SELECT id, username, email, password, nickname, promo_channel, created_at, updated_at
		FROM users WHERE email = ?
	`

	user := &User{}
	var promo sql.NullString // promo_channel is nullable (NULL on legacy/unattributed rows), normalized to the empty string
	err := m.db.QueryRow(query, email).Scan(
		&user.Id, &user.Username, &user.Email, &user.Password,
		&user.Nickname, &promo, &user.CreatedAt, &user.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, errors.New("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query user: %w", err)
	}

	user.PromoChannel = promo.String
	m.cache.Set(key, *user)
	return user, nil
}

// FindOne finds a user by ID (cache read).
func (m *UserModel) FindOne(id int64) (*User, error) {
	key := userKeyID(id)
	if cached, ok := m.cache.Get(key); ok {
		return &cached, nil
	}

	query := `
		SELECT id, username, email, password, nickname, promo_channel, created_at, updated_at
		FROM users WHERE id = ?
	`

	user := &User{}
	var promo sql.NullString
	err := m.db.QueryRow(query, id).Scan(
		&user.Id, &user.Username, &user.Email, &user.Password,
		&user.Nickname, &promo, &user.CreatedAt, &user.UpdatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, errors.New("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query user: %w", err)
	}

	user.PromoChannel = promo.String
	m.cache.Set(key, *user)
	return user, nil
}

// Update updates user info (email/nickname mutable, username immutable).
// Before invalidating, the row's old username/email are read (bypassing the
// cache to get the database truth): callers often pass a partial struct with
// only Id+Email, so the old keys must be derived from the row contents.
func (m *UserModel) Update(user *User) error {
	var oldUsername, oldEmail string
	_ = m.db.QueryRow(`SELECT username, email FROM users WHERE id = ?`, user.Id).
		Scan(&oldUsername, &oldEmail) // a failed read does not change the UPDATE's error semantics below

	query := `
		UPDATE users
		SET email = ?, nickname = ?, updated_at = ?
		WHERE id = ?
	`

	user.UpdatedAt = time.Now()
	_, err := m.db.Exec(query, user.Email, user.Nickname, user.UpdatedAt, user.Id)
	if err != nil {
		return fmt.Errorf("failed to update user: %w", err)
	}

	m.invalidateKeys(
		userKeyID(user.Id),
		userKeyUsername(oldUsername),
		userKeyEmail(oldEmail),
		userKeyEmail(user.Email), // guards against stale mappings after an A→B→A flip
	)
	return nil
}

// UpdatePromoChannel persists the registration attribution channel (GP-403).
// After the write it invalidates the user's three cache keys so subsequent
// logins read the new value via FindByUsername.
func (m *UserModel) UpdatePromoChannel(id int64, channel string) error {
	if _, err := m.db.Exec(`UPDATE users SET promo_channel = ? WHERE id = ?`, channel, id); err != nil {
		return fmt.Errorf("failed to update promo channel: %w", err)
	}
	u, err := m.FindOne(id)
	if err == nil {
		m.invalidateKeys(userKeyID(id), userKeyUsername(u.Username), userKeyEmail(u.Email))
	} else {
		m.invalidateKeys(userKeyID(id))
	}
	return nil
}

// CheckUsernameExists checks whether a username exists.
func (m *UserModel) CheckUsernameExists(username string) (bool, error) {
	query := "SELECT COUNT(*) FROM users WHERE username = ?"
	var count int
	err := m.db.QueryRow(query, username).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check username: %w", err)
	}
	return count > 0, nil
}

// CheckEmailExists checks whether an email exists.
func (m *UserModel) CheckEmailExists(email string) (bool, error) {
	query := "SELECT COUNT(*) FROM users WHERE email = ?"
	var count int
	err := m.db.QueryRow(query, email).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check email: %w", err)
	}
	return count > 0, nil
}

// CreateUsersTable creates the users table (for development).
func (m *UserModel) CreateUsersTable() error {
	// Detect the database flavor via the connection string.
	var query string
	// Since the Driver() method is unavailable, use the environment or config
	// instead; here we take a simple route: try the SQLite table format first,
	// then fall back to the MySQL format.

	// Try the SQLite format first (simpler).
	query = `
		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			email TEXT NOT NULL UNIQUE,
			password TEXT NOT NULL,
			nickname TEXT,
			promo_channel TEXT,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)
	`

	_, err := m.db.Exec(query)
	if err != nil {
		// If the SQLite format fails, try the MySQL format.
		query = `
			CREATE TABLE IF NOT EXISTS users (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				username VARCHAR(50) NOT NULL UNIQUE,
				email VARCHAR(100) NOT NULL UNIQUE,
				password VARCHAR(255) NOT NULL,
				nickname VARCHAR(100),
				promo_channel VARCHAR(64),
				created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
				INDEX idx_username (username),
				INDEX idx_email (email)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		_, err = m.db.Exec(query)
		if err != nil {
			return fmt.Errorf("failed to create users table (tried SQLite and MySQL formats): %w", err)
		}
	}

	// Backfill the column for existing databases (GP-403 registration
	// attribution channel): CREATE TABLE IF NOT EXISTS never adds columns to
	// an existing table, so follow up with an ALTER (an existing column counts
	// as success and must not block startup).
	return m.migratePromoChannel()
}

// migratePromoChannel adds the promo_channel column to a legacy users table
// (GP-403 registration attribution persistence; idempotent: enumerated via
// SQLite PRAGMA / MySQL SHOW COLUMNS, and an enumeration failure is skipped
// without blocking).
func (m *UserModel) migratePromoChannel() error {
	const name = "promo_channel"
	has := false
	if rows, err := m.db.Query(`PRAGMA table_info(users)`); err == nil {
		has = columnPresent(rows, 1, name)
		rows.Close()
	} else if rows, err := m.db.Query(`SHOW COLUMNS FROM users`); err == nil {
		// MySQL: SHOW COLUMNS (column 1 holds the column name).
		has = columnPresent(rows, 0, name)
		rows.Close()
	}
	if has {
		return nil
	}
	if _, err := m.db.Exec(`ALTER TABLE users ADD COLUMN promo_channel VARCHAR(64)`); err != nil {
		// Column already exists (concurrent) or a dialect quirk: ignore, do
		// not block.
	}
	return nil
}

// columnPresent walks a column-enumeration result set and reports whether the
// named column exists (reading column idx as the column name).
func columnPresent(rows *sql.Rows, idx int, name string) bool {
	for rows.Next() {
		cols, err := rows.Columns()
		if err != nil || idx >= len(cols) {
			return false
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return false
		}
		if s, ok := vals[idx].(string); ok && s == name {
			return true
		}
	}
	return false
}
