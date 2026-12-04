package model

// GP-201 server catalog/top-up targets: CRUD on the game_servers table.
// Ownership checks (a partner may only operate servers of its own games) are
// done in the logic layer; this file only handles data.

import (
	"database/sql"
	"errors"
	"strings"
)

const serverColumns = "id, game_id, name, region, status, sort, planned_open_at, created_at, updated_at"

func scanServer(s *GameServer) []any {
	return []any{&s.Id, &s.GameId, &s.Name, &s.Region, &s.Status, &s.Sort, &s.PlannedOpenAt, &s.CreatedAt, &s.UpdatedAt}
}

// CreateGameServer creates a server; the status is validated by the logic
// layer before being passed in (an empty string falls back to open on write).
// PlannedOpenAt is the scheduled server-open time (GP-306, RFC3339;
// empty = not scheduled).
func (m *AdminModel) CreateGameServer(gameId string, s *GameServer) (*GameServer, error) {
	now := nowUTC()
	if strings.TrimSpace(s.Status) == "" {
		s.Status = ServerStatusOpen
	}
	res, err := m.db.Exec(
		`INSERT INTO game_servers (game_id, name, region, status, sort, planned_open_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		gameId, s.Name, s.Region, s.Status, s.Sort, s.PlannedOpenAt, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &GameServer{
		Id: id, GameId: gameId, Name: s.Name, Region: s.Region, Status: s.Status,
		Sort: s.Sort, PlannedOpenAt: s.PlannedOpenAt, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// GetGameServer fetches a server by primary key.
func (m *AdminModel) GetGameServer(id int64) (*GameServer, error) {
	var s GameServer
	err := m.db.QueryRow(
		`SELECT `+serverColumns+` FROM game_servers WHERE id = ?`, id,
	).Scan(scanServer(&s)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrServerNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ListGameServers lists a game's servers, ordered by sort ascending with a
// stable id tiebreak; includeClosed=false is for the public player side
// (closed offline servers are not exposed).
func (m *AdminModel) ListGameServers(gameId string, includeClosed bool) ([]*GameServer, error) {
	q := `SELECT ` + serverColumns + ` FROM game_servers WHERE game_id = ?`
	if !includeClosed {
		q += ` AND status != '` + ServerStatusClosed + `'`
	}
	q += ` ORDER BY sort ASC, id ASC`
	rows, err := m.db.Query(q, gameId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*GameServer, 0, 8)
	for rows.Next() {
		var s GameServer
		if err := rows.Scan(scanServer(&s)...); err != nil {
			return nil, err
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

// UpdateGameServer does a full update (the logic layer reads the old values
// and merges the patch first, keeping this portable across databases;
// existence is not judged by RowsAffected — MySQL by default counts only
// changed rows, so an idempotent update would wrongly report 0).
func (m *AdminModel) UpdateGameServer(s *GameServer) (*GameServer, error) {
	now := nowUTC()
	if _, err := m.db.Exec(
		`UPDATE game_servers SET name = ?, region = ?, status = ?, sort = ?, planned_open_at = ?, updated_at = ? WHERE id = ?`,
		s.Name, s.Region, s.Status, s.Sort, s.PlannedOpenAt, now, s.Id,
	); err != nil {
		return nil, err
	}
	s.UpdatedAt = now
	return s, nil
}

// ---- GP-306 server-open reservations ----

// GP-306 servers open automatically when their schedule comes due.

// ListScheduledServers lists scheduled not-yet-open servers (planned_open_at
// non-empty, status still closed). **No time comparison in SQL**:
// planned_open_at is RFC3339 with a timezone offset, and string comparison
// across offsets does not hold (the lexicographic order of "+08:00" vs "Z" is
// misaligned); whether a server is due is decided precisely by the caller
// against the instant. Ordered by schedule ascending, so the earliest-due
// rows always fall inside the window and limit never squeezes due rows out
// (no starvation).
func (m *AdminModel) ListScheduledServers(limit int) ([]*GameServer, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := m.db.Query(
		`SELECT `+serverColumns+` FROM game_servers
		  WHERE planned_open_at != '' AND status = ?
		  ORDER BY planned_open_at ASC, id ASC LIMIT ?`,
		ServerStatusClosed, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*GameServer, 0, 8)
	for rows.Next() {
		var s GameServer
		if err := rows.Scan(scanServer(&s)...); err != nil {
			return nil, err
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

// OpenServerIfDue is a conditional UPDATE that opens a server when due
// (idempotent, guards against double-opening): status is set to open only
// while it is still closed and the schedule is untouched; false means it was
// already opened manually, rescheduled, or taken offline — when the scanner
// races a manual PATCH, whoever gets there first wins.
func (m *AdminModel) OpenServerIfDue(id int64, currentStatus, plannedOpenAt string) (bool, error) {
	if currentStatus != ServerStatusClosed || strings.TrimSpace(plannedOpenAt) == "" {
		return false, nil
	}
	res, err := m.db.Exec(
		`UPDATE game_servers SET status = ?, updated_at = ?
		  WHERE id = ? AND status = ? AND planned_open_at = ?`,
		ServerStatusOpen, nowUTC(), id, ServerStatusClosed, plannedOpenAt,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

const reservationColumns = "id, game_id, server_id, user_id, notified_at, created_at"

func scanReservation(r *ServerReservation) []any {
	return []any{&r.Id, &r.GameId, &r.ServerId, &r.UserId, &r.NotifiedAt, &r.CreatedAt}
}

// ReserveServer reserves a server-open slot (idempotent:
// UNIQUE(server_id,user_id); a duplicate reservation returns the existing row
// with created=false). Reservation semantics are validated by the logic layer
// (server ownership; only unopened servers can be reserved).
func (m *AdminModel) ReserveServer(r *ServerReservation) (*ServerReservation, bool, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO server_reservations (game_id, server_id, user_id, notified_at, created_at)
		 VALUES (?, ?, ?, '', ?)`,
		r.GameId, r.ServerId, r.UserId, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			res, err = m.db.Exec(
				`INSERT IGNORE INTO server_reservations (game_id, server_id, user_id, notified_at, created_at)
				 VALUES (?, ?, ?, '', ?)`,
				r.GameId, r.ServerId, r.UserId, now,
			)
		}
		if err != nil {
			return nil, false, err
		}
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if id, err := res.LastInsertId(); err == nil && id > 0 {
			r.Id = id
		}
		r.NotifiedAt = ""
		r.CreatedAt = now
		return r, true, nil
	}
	existing, err := m.GetReservation(r.ServerId, r.UserId)
	return existing, false, err
}

// GetReservation fetches a single reservation.
func (m *AdminModel) GetReservation(serverId, userId int64) (*ServerReservation, error) {
	var r ServerReservation
	err := m.db.QueryRow(
		`SELECT `+reservationColumns+` FROM server_reservations WHERE server_id = ? AND user_id = ?`,
		serverId, userId,
	).Scan(scanReservation(&r)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReservationNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CancelReservation cancels a reservation (deletes the row; not reserved is
// not an error — idempotent cancel).
func (m *AdminModel) CancelReservation(serverId, userId int64) error {
	_, err := m.db.Exec(`DELETE FROM server_reservations WHERE server_id = ? AND user_id = ?`, serverId, userId)
	return err
}

// ListMyReservations lists a player's own reservations (newest first).
func (m *AdminModel) ListMyReservations(userId int64, limit int) ([]*ServerReservation, error) {
	rows, err := m.db.Query(
		`SELECT `+reservationColumns+` FROM server_reservations WHERE user_id = ? ORDER BY id DESC LIMIT ?`,
		userId, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ServerReservation, 0, 8)
	for rows.Next() {
		var r ServerReservation
		if err := rows.Scan(scanReservation(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ListReservationUsersByGame lists the game-level deduplicated reservation
// audience (GP-306 version/event notification recipients).
func (m *AdminModel) ListReservationUsersByGame(gameId string, limit int) ([]int64, error) {
	rows, err := m.db.Query(
		`SELECT DISTINCT user_id FROM server_reservations WHERE game_id = ? ORDER BY user_id LIMIT ?`,
		gameId, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, 16)
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

// ListUnnotifiedReservations lists server-level reservations not yet notified
// (the server-open reminder is sent only once).
func (m *AdminModel) ListUnnotifiedReservations(serverId int64) ([]*ServerReservation, error) {
	rows, err := m.db.Query(
		`SELECT `+reservationColumns+` FROM server_reservations WHERE server_id = ? AND notified_at = '' ORDER BY id ASC`,
		serverId,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ServerReservation, 0, 8)
	for rows.Next() {
		var r ServerReservation
		if err := rows.Scan(scanReservation(&r)...); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// MarkReservationsNotified batch-marks a server's reservations as notified
// (called after the server-open reminder is delivered; the notified_at=”
// row count equals the reminder count — idempotent).
func (m *AdminModel) MarkReservationsNotified(serverId int64) error {
	_, err := m.db.Exec(
		`UPDATE server_reservations SET notified_at = ? WHERE server_id = ? AND notified_at = ''`,
		nowUTC(), serverId,
	)
	return err
}
