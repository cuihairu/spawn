package model

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
)

// timeNow is a standalone variable for test injection (there is no clock
// test yet; the seam is kept).
var timeNow = time.Now

// Open opens the database connection: a DSN containing file: or .db uses
// SQLite (development/testing), otherwise MySQL (the same detection as
// game-catalog/user-service).
func Open(dataSource string) (*sql.DB, error) {
	if strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db") {
		if err := ensureSQLiteDir(dataSource); err != nil {
			return nil, err
		}
		db, err := sql.Open("sqlite3", dataSource)
		if err != nil {
			return nil, err
		}
		// SQLite single writer: restrict to a single connection to serialize
		// all access and prevent concurrent writes from triggering
		// SQLITE_BUSY (P1-3 fix); MySQL goes concurrent via the connection
		// pool (InnoDB row locks).
		db.SetMaxOpenConns(1)
		return db, nil
	}
	return sql.Open("mysql", dataSource)
}

func ensureSQLiteDir(dsn string) error {
	path := strings.TrimPrefix(dsn, "file:")
	if idx := strings.IndexByte(path, '?'); idx >= 0 {
		path = path[:idx]
	}
	if path == "" || path == ":memory:" {
		return nil
	}
	dir := filepath.Dir(path)
	if dir == "." || dir == "/" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create sqlite dir %s: %w", dir, err)
	}
	return nil
}

// CreateTables creates the tables (idempotent). The mapping/binding DDL
// matches integration design §1.2/§2.1, plus courier_secret_enc (the AES-GCM
// ciphertext of the delegation login random password, never stored in
// plaintext) and the adapter audit table (binding/deletion/capability changes
// are audited, GP-004 convention).
func CreateTables(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS courier_game_mapping (
		  spawn_game_id   VARCHAR(64) PRIMARY KEY,
		  courier_game_id VARCHAR(64) NOT NULL,
		  env             VARCHAR(16) NOT NULL DEFAULT 'prod',
		  partner_id      INTEGER     NOT NULL DEFAULT 0,
		  capabilities    TEXT        NOT NULL DEFAULT '{"login":true,"payment":false,"download":false}',
		  created_at      VARCHAR(32) NOT NULL,
		  updated_at      VARCHAR(32) NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_mapping_scope ON courier_game_mapping (courier_game_id, env)`,
		`CREATE TABLE IF NOT EXISTS platform_courier_binding (
		  spawn_user_id      INTEGER PRIMARY KEY,
		  courier_account_id VARCHAR(64) NOT NULL,
		  courier_email      VARCHAR(255) NOT NULL DEFAULT '',
		  courier_secret_enc TEXT NOT NULL DEFAULT '',
		  status             VARCHAR(16) NOT NULL DEFAULT 'ACTIVE',
		  bind_method        VARCHAR(16) NOT NULL DEFAULT 'auto',
		  bound_at           VARCHAR(32) NOT NULL,
		  unbound_at         VARCHAR(32) NOT NULL DEFAULT '',
		  created_at         VARCHAR(32) NOT NULL,
		  updated_at         VARCHAR(32) NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_binding_courier ON platform_courier_binding (courier_account_id)`,
		`CREATE TABLE IF NOT EXISTS adapter_audit_logs (
		  id            INTEGER PRIMARY KEY AUTOINCREMENT,
		  actor_id      INTEGER NOT NULL,
		  action        VARCHAR(64) NOT NULL,
		  resource_type VARCHAR(32) NOT NULL,
		  resource_id   VARCHAR(64) NOT NULL,
		  detail        TEXT NOT NULL DEFAULT '',
		  ip            VARCHAR(64) NOT NULL DEFAULT '',
		  created_at    VARCHAR(32) NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_adapter_audit_actor ON adapter_audit_logs (actor_id, created_at)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("create table: %w", err)
		}
	}
	return nil
}

func nowStr() string {
	return timeNow().Format("2006-01-02T15:04:05.000Z")
}
