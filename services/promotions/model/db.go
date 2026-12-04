package model

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Open opens the access-domain database: a DSN containing file:/ uses SQLite
// (local file, zero config), otherwise MySQL; same probing as
// game-catalog/payments.
func Open(dataSource string) (*sql.DB, error) {
	if dataSource == "" {
		return nil, fmt.Errorf("datasource must not be empty")
	}
	driver, dsn := "sqlite3", dataSource
	if !strings.Contains(dataSource, "file:") {
		driver, dsn = "mysql", dataSource
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	// SQLite has a single writer: restrict to one connection to serialize all
	// access and prevent concurrent writes from triggering SQLITE_BUSY (P1-3
	// fix); MySQL goes concurrent via the connection pool (InnoDB row locks).
	if driver == "sqlite3" {
		db.SetMaxOpenConns(1)
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return db, nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}
