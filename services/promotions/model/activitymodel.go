package model

// GP-301 activity foundation: activity config + publish version snapshots (F18).
//
// Activity lifecycle: draft -> published (published, version snapshot
// settled) -> disabled -> revise (back to draft for editing, the next publish
// creates a new version). **Each publish produces an immutable version
// snapshot** (activity_versions.snapshot); the runtime references it via
// current_version and old versions are retained for traceability; once
// published, the current config can no longer be edited (you must revise into
// a new version).
//
// Server-owned config domain (owned by Spawn): start/end time and timezone,
// game/server/channel/audience, trigger conditions, limits, budget, stacking
// and rewards are all stored as structured config; runtime deduction of
// limits/budget and multiplier/discount calculation belong to GP-302/303/305;
// these tables persist only config and version snapshots.

import (
	"database/sql"
	"errors"
	"fmt"
)

var (
	ErrActivityNotFound = errors.New("activity not found")
	ErrVersionNotFound  = errors.New("activity version not found")
)

// Activity status.
const (
	ActivityStatusDraft     = "draft"
	ActivityStatusPublished = "published"
	ActivityStatusDisabled  = "disabled"
)

// Activity is the activity config (server_ids/audience/trigger/limits/rewards
// are JSON text, encoded/decoded by the logic layer; server-owned config
// domain, client-supplied amounts/rules are not trusted).
type Activity struct {
	Id             int64  `json:"id"`
	Name           string `json:"name"`
	GameId         string `json:"game_id"`
	Status         string `json:"status"`
	Timezone       string `json:"timezone"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
	ServerIds      string `json:"server_ids"` // JSON array; "" = all servers
	Channel        string `json:"channel"`    // "" = all channels
	Audience       string `json:"audience"`   // JSON audience tags
	TriggerSpec    string `json:"trigger_spec"`
	LimitsSpec     string `json:"limits_spec"`
	Stackable      bool   `json:"stackable"`
	StackGroup     string `json:"stack_group"`
	RewardsSpec    string `json:"rewards_spec"`
	CurrentVersion int64  `json:"current_version"`
	CreatedBy      int64  `json:"created_by"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// ActivityVersion is a publish version snapshot (immutable; live upon publish).
type ActivityVersion struct {
	Id          int64  `json:"id"`
	ActivityId  int64  `json:"activity_id"`
	Version     int64  `json:"version"`
	Snapshot    string `json:"snapshot"` // full config JSON snapshot
	PublishedBy int64  `json:"published_by"`
	PublishedAt string `json:"published_at"`
	CreatedAt   string `json:"created_at"`
}

// ActivityModel is the activity config data access.
type ActivityModel struct {
	db *sql.DB
}

func NewActivityModel(db *sql.DB) *ActivityModel {
	return &ActivityModel{db: db}
}

func (m *ActivityModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS activities (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
				start_at VARCHAR(32) NOT NULL DEFAULT '',
				end_at VARCHAR(32) NOT NULL DEFAULT '',
				server_ids TEXT NOT NULL DEFAULT '',
				channel VARCHAR(32) NOT NULL DEFAULT '',
				audience TEXT NOT NULL DEFAULT '{}',
				trigger_spec TEXT NOT NULL DEFAULT '{}',
				limits_spec TEXT NOT NULL DEFAULT '{}',
				stackable INTEGER NOT NULL DEFAULT 0,
				stack_group VARCHAR(64) NOT NULL DEFAULT '',
				rewards_spec TEXT NOT NULL DEFAULT '{}',
				current_version INTEGER NOT NULL DEFAULT 0,
				created_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS activities (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
				start_at VARCHAR(32) NOT NULL DEFAULT '',
				end_at VARCHAR(32) NOT NULL DEFAULT '',
				server_ids TEXT NOT NULL,
				channel VARCHAR(32) NOT NULL DEFAULT '',
				audience TEXT NOT NULL,
				trigger_spec TEXT NOT NULL,
				limits_spec TEXT NOT NULL,
				stackable TINYINT NOT NULL DEFAULT 0,
				stack_group VARCHAR(64) NOT NULL DEFAULT '',
				rewards_spec TEXT NOT NULL,
				current_version BIGINT NOT NULL DEFAULT 0,
				created_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				KEY idx_activity_game (game_id, status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS activity_versions (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				activity_id INTEGER NOT NULL,
				version INTEGER NOT NULL,
				snapshot TEXT NOT NULL,
				published_by INTEGER NOT NULL DEFAULT 0,
				published_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (activity_id, version)
			)`,
			`CREATE TABLE IF NOT EXISTS activity_versions (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				activity_id BIGINT NOT NULL,
				version BIGINT NOT NULL,
				snapshot TEXT NOT NULL,
				published_by BIGINT NOT NULL DEFAULT 0,
				published_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_activity_version (activity_id, version),
				KEY idx_av_activity (activity_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS activity_audit_logs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				activity_id INTEGER NOT NULL DEFAULT 0,
				actor_id INTEGER NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				detail VARCHAR(1024) NOT NULL DEFAULT '',
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS activity_audit_logs (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				activity_id BIGINT NOT NULL DEFAULT 0,
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				detail VARCHAR(1024) NOT NULL DEFAULT '',
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				KEY idx_aa_activity (activity_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create activity tables (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

const activityColumns = "id, name, game_id, status, timezone, start_at, end_at, server_ids, channel, audience, trigger_spec, limits_spec, stackable, stack_group, rewards_spec, current_version, created_by, created_at, updated_at"

func scanActivity(a *Activity) []any {
	return []any{&a.Id, &a.Name, &a.GameId, &a.Status, &a.Timezone, &a.StartAt, &a.EndAt,
		&a.ServerIds, &a.Channel, &a.Audience, &a.TriggerSpec, &a.LimitsSpec,
		&a.Stackable, &a.StackGroup, &a.RewardsSpec, &a.CurrentVersion,
		&a.CreatedBy, &a.CreatedAt, &a.UpdatedAt}
}

// Create inserts an activity draft and backfills Id.
func (m *ActivityModel) Create(a *Activity) error {
	now := nowUTC()
	a.CreatedAt, a.UpdatedAt = now, now
	res, err := m.db.Exec(
		`INSERT INTO activities (name, game_id, status, timezone, start_at, end_at, server_ids, channel, audience, trigger_spec, limits_spec, stackable, stack_group, rewards_spec, current_version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.GameId, a.Status, a.Timezone, a.StartAt, a.EndAt, a.ServerIds, a.Channel,
		a.Audience, a.TriggerSpec, a.LimitsSpec, a.Stackable, a.StackGroup, a.RewardsSpec,
		a.CurrentVersion, a.CreatedBy, a.CreatedAt, a.UpdatedAt,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	a.Id = id
	return nil
}

// Update updates the activity config (drafts only; published/disabled are
// rejected by the logic layer).
func (m *ActivityModel) Update(a *Activity) error {
	_, err := m.db.Exec(
		`UPDATE activities SET name = ?, game_id = ?, timezone = ?, start_at = ?, end_at = ?,
		   server_ids = ?, channel = ?, audience = ?, trigger_spec = ?, limits_spec = ?,
		   stackable = ?, stack_group = ?, rewards_spec = ?, updated_at = ?
		 WHERE id = ?`,
		a.Name, a.GameId, a.Timezone, a.StartAt, a.EndAt, a.ServerIds, a.Channel,
		a.Audience, a.TriggerSpec, a.LimitsSpec, a.Stackable, a.StackGroup, a.RewardsSpec,
		nowUTC(), a.Id,
	)
	return err
}

// PublishSnapshot publishes: persists an immutable version snapshot and
// advances current_version (atomic in one transaction).
func (m *ActivityModel) PublishSnapshot(activityID, version int64, snapshot string, by int64) error {
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowUTC()
	if _, err := tx.Exec(
		`INSERT INTO activity_versions (activity_id, version, snapshot, published_by, published_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		activityID, version, snapshot, by, now, now,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE activities SET current_version = ?, status = 'published', updated_at = ? WHERE id = ?`,
		version, now, activityID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// SetStatus updates the status (disable/revise).
func (m *ActivityModel) SetStatus(activityID int64, status string) error {
	_, err := m.db.Exec(
		`UPDATE activities SET status = ?, updated_at = ? WHERE id = ?`,
		status, nowUTC(), activityID,
	)
	return err
}

func (m *ActivityModel) Get(id int64) (*Activity, error) {
	var a Activity
	err := m.db.QueryRow(`SELECT `+activityColumns+` FROM activities WHERE id = ?`, id).Scan(scanActivity(&a)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrActivityNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// List lists activities (filterable by game_id/status, bounded).
func (m *ActivityModel) List(gameId, status string, limit, offset int) ([]*Activity, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + activityColumns + ` FROM activities WHERE 1=1`
	args := []any{}
	if gameId != "" {
		q += ` AND game_id = ?`
		args = append(args, gameId)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d OFFSET %d`, limit, offset)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Activity, 0, limit)
	for rows.Next() {
		var a Activity
		if err := rows.Scan(scanActivity(&a)...); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// NextVersion returns the next publish version number (starting at 1).
func (m *ActivityModel) NextVersion(activityID int64) (int64, error) {
	var max int64
	err := m.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM activity_versions WHERE activity_id = ?`, activityID).Scan(&max)
	if err != nil {
		return 0, err
	}
	return max + 1, nil
}

// ListVersions lists activity versions (newest to oldest).
func (m *ActivityModel) ListVersions(activityID int64) ([]*ActivityVersion, error) {
	rows, err := m.db.Query(
		`SELECT id, activity_id, version, snapshot, published_by, published_at, created_at
		 FROM activity_versions WHERE activity_id = ? ORDER BY version DESC`,
		activityID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ActivityVersion, 0)
	for rows.Next() {
		var v ActivityVersion
		if err := rows.Scan(&v.Id, &v.ActivityId, &v.Version, &v.Snapshot, &v.PublishedBy, &v.PublishedAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

// GetVersion fetches the snapshot of a specific version.
func (m *ActivityModel) GetVersion(activityID, version int64) (*ActivityVersion, error) {
	var v ActivityVersion
	err := m.db.QueryRow(
		`SELECT id, activity_id, version, snapshot, published_by, published_at, created_at
		 FROM activity_versions WHERE activity_id = ? AND version = ?`,
		activityID, version,
	).Scan(&v.Id, &v.ActivityId, &v.Version, &v.Snapshot, &v.PublishedBy, &v.PublishedAt, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// HasSnapshots reports whether the activity has ever published a version.
func (m *ActivityModel) HasSnapshots(activityID int64) (bool, error) {
	version, err := m.NextVersion(activityID)
	if err != nil {
		return false, err
	}
	return version > 1, nil
}

// ActivityAuditLog is an audit record of activity config operations
// (actor/action/detail/ip).
type ActivityAuditLog struct {
	Id         int64  `json:"id"`
	ActivityId int64  `json:"activity_id"`
	ActorId    int64  `json:"actor_id"`
	ActorRole  string `json:"actor_role"`
	Action     string `json:"action"`
	Detail     string `json:"detail"`
	Ip         string `json:"ip"`
	CreatedAt  string `json:"created_at"`
}

// LogAudit writes an activity audit record.
func (m *ActivityModel) LogAudit(log *ActivityAuditLog) error {
	_, err := m.db.Exec(
		`INSERT INTO activity_audit_logs (activity_id, actor_id, actor_role, action, detail, ip, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		log.ActivityId, log.ActorId, log.ActorRole, log.Action, log.Detail, log.Ip, nowUTC(),
	)
	return err
}

// ListAudit lists activity audit records (empty activityId = all, bounded).
func (m *ActivityModel) ListAudit(activityID int64, limit int) ([]*ActivityAuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, activity_id, actor_id, actor_role, action, detail, ip, created_at FROM activity_audit_logs WHERE 1=1`
	args := []any{}
	if activityID > 0 {
		q += ` AND activity_id = ?`
		args = append(args, activityID)
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ActivityAuditLog, 0, limit)
	for rows.Next() {
		var a ActivityAuditLog
		if err := rows.Scan(&a.Id, &a.ActivityId, &a.ActorId, &a.ActorRole, &a.Action, &a.Detail, &a.Ip, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// PublishedActivity is a published activity for runtime matching (referencing
// the current version snapshot).
type PublishedActivity struct {
	ActivityId int64  `json:"activity_id"`
	Version    int64  `json:"version"`
	Snapshot   string `json:"snapshot"` // full config JSON at publish time (immutable)
}

// ListPublishedSnapshots returns the published activities of a game with
// their current version snapshots (the GP-302 runtime matches against
// snapshots referenced by current_version and never reads the mutable draft
// row — later draft edits do not affect the running version).
func (m *ActivityModel) ListPublishedSnapshots(gameID string) ([]PublishedActivity, error) {
	rows, err := m.db.Query(
		`SELECT a.id, v.version, v.snapshot
		   FROM activities a
		   JOIN activity_versions v ON v.activity_id = a.id AND v.version = a.current_version
		  WHERE a.status = 'published' AND a.game_id = ?
		  ORDER BY a.id ASC`, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PublishedActivity
	for rows.Next() {
		var p PublishedActivity
		if err := rows.Scan(&p.ActivityId, &p.Version, &p.Snapshot); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
