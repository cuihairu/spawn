package model

// GP-403 single-level channel promos (F22): channel code registration, promo
// link clicks, attribution windows, channel package (download) tracking, and
// change history (reuses audit_logs). Tables are created in CreateAdminTables
// (same batch as reviews/favorites); CRUD lives in this file (same shape as
// userreviewmodel.go: methods hang off *AdminModel; ownership and role checks
// live in the logic layer).
//
// Scope boundary: only single-level attribution (channel → user) is done; no
// multi-level agency is introduced (no parent_id column; agency tiers are not
// introduced by this task by default).

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Channel statuses: a disabled channel's promo links stop counting clicks and
// stop attributing (existing clicks are unaffected).
const (
	PromoChannelActive   = "active"
	PromoChannelDisabled = "disabled"
)

// Click kinds: click = promo link landing click (starts the attribution
// window); download = channel package download (channel package tracking
// count).
const (
	PromoClickClick    = "click"
	PromoClickDownload = "download"
)

// PromoChannel is a promo channel (single level). Code is the channel code
// (promo link ?channel=<code>), globally unique; AttributionWindowHours is
// the attribution window in hours — registrations past the window after a
// click are not counted for the channel.
type PromoChannel struct {
	Id                     int64  `json:"id"`
	Code                   string `json:"code"`
	Name                   string `json:"name"`
	AttributionWindowHours int64  `json:"attribution_window_hours"`
	Status                 string `json:"status"`
	CreatedAt              string `json:"created_at"`
	UpdatedAt              string `json:"updated_at"`
}

// PromoClick is a promo click/download record. ClickId is unique (carried by
// the client, replay-idempotent); Channel duplicates the channel code so
// history stays readable after a channel rename; UserId is written back on an
// attribution hit.
type PromoClick struct {
	Id         int64  `json:"id"`
	ClickId    string `json:"click_id"`
	ChannelId  int64  `json:"channel_id"`
	Channel    string `json:"channel"`
	UserId     int64  `json:"user_id"`
	Kind       string `json:"kind"`
	GameId     string `json:"game_id"`
	OccurredAt string `json:"occurred_at"`
	CreatedAt  string `json:"created_at"`
}

// ChannelStats holds channel package/channel effectiveness counts (within
// the window).
type ChannelStats struct {
	Clicks     int64 `json:"clicks"`
	Downloads  int64 `json:"downloads"`
	Attributes int64 `json:"attributed_users"`
}

// ---- channel registration ----

// CreatePromoChannel creates a channel; a code colliding with the unique key
// is mapped to 409 by the logic layer.
func (m *AdminModel) CreatePromoChannel(code, name string, windowHours int64) (*PromoChannel, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`INSERT INTO promo_channels (code, name, attribution_window_hours, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		code, name, windowHours, PromoChannelActive, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &PromoChannel{
		Id: id, Code: code, Name: name,
		AttributionWindowHours: windowHours, Status: PromoChannelActive,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

// GetPromoChannel fetches a channel by primary key
// (missing → ErrPromoChannelNotFound).
func (m *AdminModel) GetPromoChannel(id int64) (*PromoChannel, error) {
	return scanPromoChannel(m.db.QueryRow(
		`SELECT id, code, name, attribution_window_hours, status, created_at, updated_at
		 FROM promo_channels WHERE id = ?`, id))
}

// GetPromoChannelByCode fetches a channel by code (promo link resolution
// entry).
func (m *AdminModel) GetPromoChannelByCode(code string) (*PromoChannel, error) {
	return scanPromoChannel(m.db.QueryRow(
		`SELECT id, code, name, attribution_window_hours, status, created_at, updated_at
		 FROM promo_channels WHERE code = ?`, code))
}

// ListPromoChannels lists channels (newest first).
func (m *AdminModel) ListPromoChannels(limit, offset int) ([]*PromoChannel, error) {
	rows, err := m.db.Query(
		`SELECT id, code, name, attribution_window_hours, status, created_at, updated_at
		 FROM promo_channels ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*PromoChannel{}
	for rows.Next() {
		var c PromoChannel
		if err := rows.Scan(&c.Id, &c.Code, &c.Name, &c.AttributionWindowHours,
			&c.Status, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	return list, rows.Err()
}

// UpdatePromoChannel updates the channel name/attribution window; after the
// window is tightened, facts already recorded for existing clicks under the
// old window are not rewritten (historical settlement is unchanged; only
// later new clicks are affected).
func (m *AdminModel) UpdatePromoChannel(id int64, name string, windowHours int64) (*PromoChannel, error) {
	now := nowUTC()
	if _, err := m.db.Exec(
		`UPDATE promo_channels SET name = ?, attribution_window_hours = ?, updated_at = ? WHERE id = ?`,
		name, windowHours, now, id); err != nil {
		return nil, err
	}
	return m.GetPromoChannel(id)
}

// SetPromoChannelStatus enables/disables a channel.
func (m *AdminModel) SetPromoChannelStatus(id int64, status string) (*PromoChannel, error) {
	now := nowUTC()
	if _, err := m.db.Exec(
		`UPDATE promo_channels SET status = ?, updated_at = ? WHERE id = ?`, status, now, id); err != nil {
		return nil, err
	}
	return m.GetPromoChannel(id)
}

func scanPromoChannel(row *sql.Row) (*PromoChannel, error) {
	var c PromoChannel
	if err := row.Scan(&c.Id, &c.Code, &c.Name, &c.AttributionWindowHours,
		&c.Status, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrPromoChannelNotFound
		}
		return nil, err
	}
	return &c, nil
}

// ---- clicks and attribution ----

// RecordPromoClick records one click/download; the click_id unique key makes
// it idempotent (replays return the existing record).
func (m *AdminModel) RecordPromoClick(clickId string, ch *PromoChannel, kind, gameId string, now string) (*PromoClick, error) {
	if now == "" {
		now = nowUTC()
	}
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO promo_clicks (click_id, channel_id, channel, kind, game_id, occurred_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		clickId, ch.Id, ch.Code, kind, gameId, now, now,
	)
	if err != nil {
		// MySQL: no OR IGNORE syntax, fall back to INSERT IGNORE (detected via
		// the syntax error, same shape as servermodel/userreviewmodel)
		msg := err.Error()
		if !strings.Contains(msg, "syntax") && !strings.Contains(msg, "near") {
			return nil, err
		}
		res, err = m.db.Exec(
			`INSERT IGNORE INTO promo_clicks (click_id, channel_id, channel, kind, game_id, occurred_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			clickId, ch.Id, ch.Code, kind, gameId, now, now,
		)
		if err != nil {
			return nil, err
		}
	}
	var id int64
	var affected int64
	if affected, err = res.RowsAffected(); err != nil {
		return nil, err
	}
	if affected == 0 {
		// idempotent hit: read back the existing record (a replay does not
		// change the attribution result)
		return m.GetPromoClick(clickId)
	}
	if id, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	return &PromoClick{
		Id: id, ClickId: clickId, ChannelId: ch.Id, Channel: ch.Code,
		Kind: kind, GameId: gameId, OccurredAt: now, CreatedAt: now,
	}, nil
}

// GetPromoClick fetches a click record by click_id
// (missing → ErrPromoClickNotFound).
func (m *AdminModel) GetPromoClick(clickId string) (*PromoClick, error) {
	return scanPromoClick(m.db.QueryRow(
		`SELECT id, click_id, channel_id, channel, user_id, kind, game_id, occurred_at, created_at
		 FROM promo_clicks WHERE click_id = ?`, clickId))
}

// MarkClickAttributed marks an attribution hit: writes the attributed user
// back onto the click. Attribution is possible while user_id is unclaimed
// (=0); already attributed to the same user counts as an idempotent hit
// (returns true without writing again); attributed to someone else is never
// overwritten (one click, one attribution; channels do not steal claims).
func (m *AdminModel) MarkClickAttributed(clickId string, userId int64) (bool, error) {
	cur, err := m.GetPromoClick(clickId)
	if err != nil {
		return false, err
	}
	if cur.UserId == userId {
		return true, nil
	}
	if cur.UserId > 0 {
		return false, nil
	}
	res, err := m.db.Exec(
		`UPDATE promo_clicks SET user_id = ? WHERE click_id = ? AND user_id = 0`,
		userId, clickId)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func scanPromoClick(row *sql.Row) (*PromoClick, error) {
	var c PromoClick
	if err := row.Scan(&c.Id, &c.ClickId, &c.ChannelId, &c.Channel, &c.UserId,
		&c.Kind, &c.GameId, &c.OccurredAt, &c.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrPromoClickNotFound
		}
		return nil, err
	}
	return &c, nil
}

// ChannelStats computes channel package/channel effectiveness counts over an
// occurred_at range (string comparison over a closed interval: occurred_at is
// fixed-width RFC3339, so lexicographic order equals time order).
//
// Convention note: the kind constants are inlined as SQL literals rather than
// placeholders — the ? inside the SELECT appears earlier in the statement
// text than the WHERE ones, and if everything went through placeholders the
// channel/from/to parameters would be swallowed by the CASE expressions
// (SQLite numbers ? by text position), the conditions would never match and
// the aggregates would return NULL. COALESCE guards the empty set (SUM is
// NULL with no records).
func (m *AdminModel) ChannelStats(channelCode string, from, to string) (*ChannelStats, error) {
	s := &ChannelStats{}
	args := []any{channelCode}
	where := `WHERE channel = ?`
	if from != "" {
		where += ` AND occurred_at >= ?`
		args = append(args, from)
	}
	if to != "" {
		where += ` AND occurred_at <= ?`
		args = append(args, to)
	}
	quote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
	query := `SELECT
			COALESCE(SUM(CASE WHEN kind = ` + quote(PromoClickClick) + ` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind = ` + quote(PromoClickDownload) + ` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind = ` + quote(PromoClickClick) + ` AND user_id > 0 THEN 1 ELSE 0 END), 0)
		 FROM promo_clicks ` + where
	if err := m.db.QueryRow(query, args...).Scan(&s.Clicks, &s.Downloads, &s.Attributes); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s, nil
		}
		return nil, err
	}
	return s, nil
}

// PrunePromoClicks archives channel clicks: first delete rows past the time
// retention window (occurred_at < cutoff), then, if the remaining rows exceed
// maxRows, trim the earliest-occurring ones down to the cap (capacity guard
// against unbounded growth from sustained writes under extreme traffic).
// Empty cutoff = no time-based cleanup; maxRows <= 0 = no capacity trimming.
// Returns the total rows deleted in this round. occurred_at is fixed-width
// RFC3339, so string comparison equals time order (same convention as
// ChannelStats). Capacity trimming uses a nested derived table (same shape on
// both SQLite/MySQL dialects; MySQL does not allow an UPDATE/DELETE target
// table to appear at the direct FROM level of a subquery, hence the extra
// wrapping layer).
func (m *AdminModel) PrunePromoClicks(cutoff string, maxRows int64) (int64, error) {
	var total int64
	if cutoff != "" {
		res, err := m.db.Exec(`DELETE FROM promo_clicks WHERE occurred_at < ?`, cutoff)
		if err != nil {
			return total, err
		}
		if n, err := res.RowsAffected(); err == nil {
			total += n
		}
	}
	if maxRows <= 0 {
		return total, nil
	}
	var cnt int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM promo_clicks`).Scan(&cnt); err != nil {
		return total, err
	}
	excess := cnt - maxRows
	if excess <= 0 {
		return total, nil
	}
	res, err := m.db.Exec(
		`DELETE FROM promo_clicks WHERE id IN (
			SELECT id FROM (
				SELECT id FROM promo_clicks ORDER BY occurred_at ASC, id ASC LIMIT ?
			) t
		)`, excess)
	if err != nil {
		return total, err
	}
	if n, err := res.RowsAffected(); err == nil {
		total += n
	}
	return total, nil
}

// IsClickWithinWindow decides the attribution window: click time + window
// hours >= occurrence time. Empty occurred is treated as "just now" (the
// caller guards it). Parse failure counts as outside the window
// (fail-closed, so registrations that cannot be bounded are not credited to
// channel performance).
func IsClickWithinWindow(clickAt string, windowHours int64, at string) bool {
	clicked, err := time.Parse(time.RFC3339, clickAt)
	if err != nil {
		return false
	}
	if at == "" {
		return true
	}
	happened, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return false
	}
	return !happened.After(clicked.Add(time.Duration(windowHours) * time.Hour))
}
