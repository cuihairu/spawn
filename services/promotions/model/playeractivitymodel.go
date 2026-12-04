package model

// GP-303 returning-player audience source: account x game activity records
// (login behavior facts).
//
// Facts are reported by courier-adapter via S2S POST /internal/player-activity
// after a game session is successfully issued (outbox at-least-once
// re-delivery); this table keeps the most recent activity and the one before.
// When evaluating returning-player activities, the verdict uses the "previous
// activity moment" (previous_active_at) against the activity-configured
// absence threshold: a player who was active before and has been absent for
// >= the threshold days prior to this return counts as returning. No history
// at all (previous_active_at empty) = first seen, not returning (fail-closed).
//
// The measure (absence-days threshold) is set by ops per activity via
// audience.returning_threshold_days; the mechanism layer hardcodes no business
// value (default 30, see defaultReturningThresholdDays in logic.rewardrules).
//
// Times are always normalized to UTC RFC3339Nano for storage (fixed-length,
// same format: string comparison equals time comparison, unlike mixing
// "+08:00" offsets — cross-timezone offsets must be parsed into instants
// before comparing).

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrPlayerActivityNotFound means no activity record exists (no history).
var ErrPlayerActivityNotFound = errors.New("player activity not found")

// PlayerActivity is an account x game activity row.
type PlayerActivity struct {
	AccountId        string `json:"account_id"`
	GameId           string `json:"game_id"`
	LastActiveAt     string `json:"last_active_at"`
	PreviousActiveAt string `json:"previous_active_at"`
	UpdatedAt        string `json:"updated_at"`
}

// PlayerActivityModel is the activity record data access.
type PlayerActivityModel struct {
	db *sql.DB
}

func NewPlayerActivityModel(db *sql.DB) *PlayerActivityModel {
	return &PlayerActivityModel{db: db}
}

// CreateTables creates the activity table (SQLite first, fall back to MySQL
// on failure, same as GP-301).
func (m *PlayerActivityModel) CreateTables() error {
	_, err := m.db.Exec(`CREATE TABLE IF NOT EXISTS activity_player_activity (
		account_id        VARCHAR(64) NOT NULL,
		game_id           VARCHAR(64) NOT NULL,
		last_active_at    VARCHAR(40) NOT NULL DEFAULT '',
		previous_active_at VARCHAR(40) NOT NULL DEFAULT '',
		updated_at        VARCHAR(40) NOT NULL DEFAULT '',
		PRIMARY KEY (account_id, game_id)
	)`)
	if err == nil {
		return nil
	}
	_, err2 := m.db.Exec(`CREATE TABLE IF NOT EXISTS activity_player_activity (
		account_id        VARCHAR(64) NOT NULL,
		game_id           VARCHAR(64) NOT NULL,
		last_active_at    VARCHAR(40) NOT NULL DEFAULT '',
		previous_active_at VARCHAR(40) NOT NULL DEFAULT '',
		updated_at        VARCHAR(40) NOT NULL DEFAULT '',
		PRIMARY KEY (account_id, game_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err2 != nil {
		return fmt.Errorf("failed to create player activity table (tried both SQLite and MySQL forms): %v", err2)
	}
	return nil
}

// RecordActivity records one activity fact (S2S report). activeAt must be
// normalized UTC RFC3339Nano (already normalized in the logic layer). It only
// advances when activeAt > the current last_active_at (previous = the old
// last); out-of-order/duplicate replays are no-ops — this prevents outbox
// at-least-once re-delivery from rolling last back or corrupting previous.
// First-seen inserts have previous empty (no history).
func (m *PlayerActivityModel) RecordActivity(accountID, gameID, activeAt string) error {
	now := nowUTCnano()
	// SQLite: single-statement conditional advance, atomic (single-connection
	// serialization + conditional expressions guard against out-of-order replays).
	_, err := m.db.Exec(
		`INSERT INTO activity_player_activity (account_id, game_id, last_active_at, previous_active_at, updated_at)
		 VALUES (?, ?, ?, '', ?)
		 ON CONFLICT(account_id, game_id) DO UPDATE SET
		   previous_active_at = CASE WHEN excluded.last_active_at > last_active_at THEN last_active_at ELSE previous_active_at END,
		   last_active_at     = CASE WHEN excluded.last_active_at > last_active_at THEN excluded.last_active_at ELSE last_active_at END,
		   updated_at         = CASE WHEN excluded.last_active_at > last_active_at THEN excluded.updated_at ELSE updated_at END`,
		accountID, gameID, activeAt, now,
	)
	if err == nil {
		return nil
	}
	// MySQL: same conditional advance via ON DUPLICATE KEY UPDATE.
	_, err2 := m.db.Exec(
		`INSERT INTO activity_player_activity (account_id, game_id, last_active_at, previous_active_at, updated_at)
		 VALUES (?, ?, ?, '', ?)
		 ON DUPLICATE KEY UPDATE
		   previous_active_at = IF(VALUES(last_active_at) > last_active_at, last_active_at, previous_active_at),
		   last_active_at     = IF(VALUES(last_active_at) > last_active_at, VALUES(last_active_at), last_active_at),
		   updated_at         = IF(VALUES(last_active_at) > last_active_at, VALUES(updated_at), updated_at)`,
		accountID, gameID, activeAt, now,
	)
	if err2 != nil {
		return fmt.Errorf("failed to record activity fact: %v", err2)
	}
	return nil
}

// GetPlayerActivity reads one row; returns ErrPlayerActivityNotFound if absent.
func (m *PlayerActivityModel) GetPlayerActivity(accountID, gameID string) (*PlayerActivity, error) {
	var a PlayerActivity
	err := m.db.QueryRow(
		`SELECT account_id, game_id, last_active_at, previous_active_at, updated_at
		 FROM activity_player_activity WHERE account_id = ? AND game_id = ?`,
		accountID, gameID,
	).Scan(&a.AccountId, &a.GameId, &a.LastActiveAt, &a.PreviousActiveAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPlayerActivityNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// nowUTCnano normalizes the current instant: UTC RFC3339Nano (fixed-length,
// same format, string-comparable).
func nowUTCnano() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
