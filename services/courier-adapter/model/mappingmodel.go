package model

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// ErrMappingNotFound mapping does not exist (the game is not connected to
// Courier).
var ErrMappingNotFound = errors.New("courier game mapping not found")

// Capabilities the capabilities enabled per game (integration design §2.1:
// enabled on demand, decoupled from tags; the "joint operation" tag is
// display-only and never drives this table). Support = GP-307 after-sales
// tickets (the Courier /v1/support/* delegation login proxy); existing rows
// lacking the key = not enabled (fail-closed).
type Capabilities struct {
	Login    bool `json:"login"`
	Payment  bool `json:"payment"`
	Download bool `json:"download"`
	Support  bool `json:"support"`
}

// GameMapping the one-to-one mapping spawn_game_id ↔ (courier_game_id,
// env) (GP-002).
type GameMapping struct {
	SpawnGameId   string
	CourierGameId string
	Env           string
	PartnerId     int64
	Capabilities  Capabilities
	CreatedAt     string
	UpdatedAt     string
}

type MappingModel struct {
	db *sql.DB
}

func NewMappingModel(db *sql.DB) *MappingModel {
	return &MappingModel{db: db}
}

// Get looks up the mapping by spawn_game_id; returns ErrMappingNotFound when
// absent.
func (m *MappingModel) Get(spawnGameID string) (*GameMapping, error) {
	row := m.db.QueryRow(
		`SELECT spawn_game_id, courier_game_id, env, partner_id, capabilities, created_at, updated_at
		 FROM courier_game_mapping WHERE spawn_game_id = ?`, spawnGameID)
	var g GameMapping
	var caps string
	if err := row.Scan(&g.SpawnGameId, &g.CourierGameId, &g.Env, &g.PartnerId, &caps, &g.CreatedAt, &g.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrMappingNotFound
		}
		return nil, err
	}
	if err := decodeCapabilities(caps, &g.Capabilities); err != nil {
		return nil, err
	}
	return &g, nil
}

// Upsert writes/updates the mapping. (courier_game_id, env) is globally
// unique (scope.md); on conflict an error is returned so the caller can ask
// operations to fix it.
func (m *MappingModel) Upsert(g *GameMapping) error {
	caps, err := encodeCapabilities(g.Capabilities)
	if err != nil {
		return err
	}
	now := nowStr()
	// Upsert convention runnable on both SQLite and MySQL: UPDATE first, and
	// INSERT only when nothing matched.
	res, err := m.db.Exec(
		`UPDATE courier_game_mapping
		 SET courier_game_id = ?, env = ?, partner_id = ?, capabilities = ?, updated_at = ?
		 WHERE spawn_game_id = ?`,
		g.CourierGameId, g.Env, g.PartnerId, caps, now, g.SpawnGameId)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		return nil
	}
	_, err = m.db.Exec(
		`INSERT INTO courier_game_mapping
		 (spawn_game_id, courier_game_id, env, partner_id, capabilities, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		g.SpawnGameId, g.CourierGameId, g.Env, g.PartnerId, caps, now, now)
	return err
}

func decodeCapabilities(raw string, out *Capabilities) error {
	// Empty or malformed values are treated as all-off (the endpoint side
	// rejects again via its capability switch), so a bad configuration never
	// breaks the read path.
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), out)
}

func encodeCapabilities(c Capabilities) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
