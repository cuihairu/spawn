package model

// GP-304 gift pack domain: gift pack presentation (gift_packs config), code
// inventory (gift_pack_codes), claim records (gift_pack_claims, with per_user
// claim limits and idempotency). In-game redemption boundary: a claim produces
// a claim record + (for code packs) a redemption code; actual content delivery
// goes through the game-server seam (same signed callback as GP-203) or
// Courier /v1/cdk (Frozen v1, idempotent by account+code) — Courier F62 has
// landed, but wiring the Spawn->Courier cdk/mail client is a separate step,
// see todo.
//
// Idempotency/claim limits: UNIQUE(pack_id, account_id, request_id) is the
// idempotency anchor (client idempotency key; resubmitting returns the
// existing claim instead of adding one); UNIQUE(pack_id, account_id,
// claim_index) is the slot anchor — when concurrent claims race for the last
// slot, the unique conflict is the claim limit, so nothing is over-issued.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrGiftPackNotFound          = errors.New("gift pack not found")
	ErrGiftPackCodeNotFound      = errors.New("gift pack code not found")
	ErrGiftPackClaimNotFound     = errors.New("gift pack claim not found")
	ErrGiftPackClaimTotalReached = errors.New("gift pack claim total limit reached")
)

// GiftPackStatus / CodeStatus / ClaimStatus status constants.
const (
	GiftPackStatusDraft     = "draft"
	GiftPackStatusPublished = "published"
	GiftPackStatusDisabled  = "disabled"

	CodeStatusAvailable = "available"
	CodeStatusIssued    = "issued"
	CodeStatusUsed      = "used"
	CodeStatusDisabled  = "disabled"

	ClaimStatusClaimed = "claimed"
	ClaimStatusRevoked = "revoked"
)

// GiftPack is the gift pack config (server-owned config domain).
type GiftPack struct {
	Id           int64  `json:"id"`
	Name         string `json:"name"`
	GameId       string `json:"game_id"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	Timezone     string `json:"timezone"`
	StartAt      string `json:"start_at"`
	EndAt        string `json:"end_at"`
	ServerIds    string `json:"server_ids"` // JSON array
	Channel      string `json:"channel"`
	Audience     string `json:"audience"` // JSON object
	PerUserLimit int64  `json:"per_user_limit"`
	TotalLimit   int64  `json:"total_limit"` // total claim limit (0 = unlimited)
	CodeRequired bool   `json:"code_required"`
	Content      string `json:"content"` // JSON object (items etc.)
	CreatedBy    int64  `json:"created_by"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// GiftPackCode is a redemption code (code inventory).
type GiftPackCode struct {
	Id        int64  `json:"id"`
	PackId    int64  `json:"pack_id"`
	Code      string `json:"code"`
	Status    string `json:"status"`
	AccountId string `json:"account_id"`
	ClaimId   int64  `json:"claim_id"`
	IssuedAt  string `json:"issued_at"`
	UsedAt    string `json:"used_at"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

// GiftPackClaim is a claim record (claim-limit slot + idempotency key).
type GiftPackClaim struct {
	Id         int64  `json:"id"`
	PackId     int64  `json:"pack_id"`
	AccountId  string `json:"account_id"`
	GameId     string `json:"game_id"`
	ServerId   int64  `json:"server_id"`
	RoleId     string `json:"role_id"`
	CodeId     int64  `json:"code_id"`
	ClaimIndex int64  `json:"claim_index"`
	RequestId  string `json:"request_id"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
}

// GiftPackModel is the gift pack domain data access (three tables share one db).
type GiftPackModel struct {
	db *sql.DB
}

func NewGiftPackModel(db *sql.DB) *GiftPackModel {
	return &GiftPackModel{db: db}
}

func (m *GiftPackModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS gift_packs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				timezone VARCHAR(64) NOT NULL,
				start_at VARCHAR(32) NOT NULL,
				end_at VARCHAR(32) NOT NULL,
				server_ids TEXT NOT NULL DEFAULT '',
				channel VARCHAR(32) NOT NULL DEFAULT '',
				audience TEXT NOT NULL DEFAULT '{}',
				per_user_limit INTEGER NOT NULL DEFAULT 1,
				total_limit INTEGER NOT NULL DEFAULT 0,
				code_required INTEGER NOT NULL DEFAULT 0,
				content TEXT NOT NULL,
				created_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS gift_packs (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				name VARCHAR(128) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				description TEXT NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				timezone VARCHAR(64) NOT NULL,
				start_at VARCHAR(32) NOT NULL,
				end_at VARCHAR(32) NOT NULL,
				server_ids TEXT NOT NULL,
				channel VARCHAR(32) NOT NULL DEFAULT '',
				audience TEXT NOT NULL,
				per_user_limit BIGINT NOT NULL DEFAULT 1,
				total_limit BIGINT NOT NULL DEFAULT 0,
				code_required TINYINT(1) NOT NULL DEFAULT 0,
				content TEXT NOT NULL,
				created_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				KEY idx_packs_game_status (game_id, status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS gift_pack_codes (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				pack_id INTEGER NOT NULL,
				code VARCHAR(128) NOT NULL UNIQUE,
				status VARCHAR(16) NOT NULL DEFAULT 'available',
				account_id VARCHAR(64) NOT NULL DEFAULT '',
				claim_id INTEGER NOT NULL DEFAULT 0,
				issued_at VARCHAR(32) NOT NULL DEFAULT '',
				used_at VARCHAR(32) NOT NULL DEFAULT '',
				expires_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS gift_pack_codes (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				pack_id BIGINT NOT NULL,
				code VARCHAR(128) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'available',
				account_id VARCHAR(64) NOT NULL DEFAULT '',
				claim_id BIGINT NOT NULL DEFAULT 0,
				issued_at VARCHAR(32) NOT NULL DEFAULT '',
				used_at VARCHAR(32) NOT NULL DEFAULT '',
				expires_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_pack_code (pack_id, code),
				KEY idx_codes_pack_status (pack_id, status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS gift_pack_claims (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				pack_id INTEGER NOT NULL,
				account_id VARCHAR(64) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				server_id INTEGER NOT NULL DEFAULT 0,
				role_id VARCHAR(128) NOT NULL DEFAULT '',
				code_id INTEGER NOT NULL DEFAULT 0,
				claim_index INTEGER NOT NULL,
				request_id VARCHAR(128) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'claimed',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (pack_id, account_id, request_id),
				UNIQUE (pack_id, account_id, claim_index)
			)`,
			`CREATE TABLE IF NOT EXISTS gift_pack_claims (
				id BIGINT PRIMARY KEY AUTO_INCREMENT,
				pack_id BIGINT NOT NULL,
				account_id VARCHAR(64) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				server_id BIGINT NOT NULL DEFAULT 0,
				role_id VARCHAR(128) NOT NULL DEFAULT '',
				code_id BIGINT NOT NULL DEFAULT 0,
				claim_index BIGINT NOT NULL,
				request_id VARCHAR(128) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'claimed',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uk_claim_request (pack_id, account_id, request_id),
				UNIQUE KEY uk_claim_index (pack_id, account_id, claim_index),
				KEY idx_claims_account (account_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create gift pack tables (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

const giftPackColumns = "id, name, game_id, description, status, timezone, start_at, end_at, server_ids, channel, audience, per_user_limit, total_limit, code_required, content, created_by, created_at, updated_at"

func scanGiftPack(p *GiftPack) []any {
	return []any{&p.Id, &p.Name, &p.GameId, &p.Description, &p.Status, &p.Timezone,
		&p.StartAt, &p.EndAt, &p.ServerIds, &p.Channel, &p.Audience, &p.PerUserLimit,
		&p.TotalLimit, &p.CodeRequired, &p.Content, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt}
}

const giftPackCodeColumns = "id, pack_id, code, status, account_id, claim_id, issued_at, used_at, expires_at, created_at"

func scanGiftPackCode(c *GiftPackCode) []any {
	return []any{&c.Id, &c.PackId, &c.Code, &c.Status, &c.AccountId, &c.ClaimId,
		&c.IssuedAt, &c.UsedAt, &c.ExpiresAt, &c.CreatedAt}
}

const giftPackClaimColumns = "id, pack_id, account_id, game_id, server_id, role_id, code_id, claim_index, request_id, status, created_at"

func scanGiftPackClaim(c *GiftPackClaim) []any {
	return []any{&c.Id, &c.PackId, &c.AccountId, &c.GameId, &c.ServerId, &c.RoleId,
		&c.CodeId, &c.ClaimIndex, &c.RequestId, &c.Status, &c.CreatedAt}
}

// Create creates a gift pack (draft) and backfills the auto-increment ID.
func (m *GiftPackModel) Create(p *GiftPack) error {
	now := nowUTC()
	p.CreatedAt, p.UpdatedAt = now, now
	res, err := m.db.Exec(
		`INSERT INTO gift_packs (name, game_id, description, status, timezone, start_at, end_at, server_ids, channel, audience, per_user_limit, total_limit, code_required, content, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.GameId, p.Description, p.Status, p.Timezone, p.StartAt, p.EndAt,
		p.ServerIds, p.Channel, p.Audience, p.PerUserLimit, p.TotalLimit, p.CodeRequired, p.Content,
		p.CreatedBy, now, now,
	)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id > 0 {
		p.Id = id
	}
	return nil
}

// Update updates the draft config (does not change status/created_at).
func (m *GiftPackModel) Update(p *GiftPack) error {
	_, err := m.db.Exec(
		`UPDATE gift_packs SET name=?, description=?, timezone=?, start_at=?, end_at=?, server_ids=?, channel=?, audience=?, per_user_limit=?, total_limit=?, code_required=?, content=?, updated_at=? WHERE id=?`,
		p.Name, p.Description, p.Timezone, p.StartAt, p.EndAt, p.ServerIds, p.Channel,
		p.Audience, p.PerUserLimit, p.TotalLimit, p.CodeRequired, p.Content, nowUTC(), p.Id,
	)
	return err
}

// SetStatus transitions the status (publish/disable/revise).
func (m *GiftPackModel) SetStatus(id int64, status string) error {
	_, err := m.db.Exec(`UPDATE gift_packs SET status=?, updated_at=? WHERE id=?`, status, nowUTC(), id)
	return err
}

func (m *GiftPackModel) Get(id int64) (*GiftPack, error) {
	var p GiftPack
	err := m.db.QueryRow(`SELECT `+giftPackColumns+` FROM gift_packs WHERE id=?`, id).
		Scan(scanGiftPack(&p)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGiftPackNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// List is the admin-side list (filterable by game_id/status, bounded to 100).
func (m *GiftPackModel) List(gameID, status string, limit int) ([]*GiftPack, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where, args := []string{"1=1"}, []any{}
	if gameID != "" {
		where = append(where, "game_id = ?")
		args = append(args, gameID)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	rows, err := m.db.Query(
		`SELECT `+giftPackColumns+` FROM gift_packs WHERE `+strings.Join(where, " AND ")+
			` ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GiftPack
	for rows.Next() {
		var p GiftPack
		if err := rows.Scan(scanGiftPack(&p)...); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// ListPublishedByGame lists the gift packs visible to players (published +
// start/end covering now; server filtering is decided by the caller from the
// server_ids JSON, same basis as activity matching).
func (m *GiftPackModel) ListPublishedByGame(gameID, now string) ([]*GiftPack, error) {
	rows, err := m.db.Query(
		`SELECT `+giftPackColumns+` FROM gift_packs
		 WHERE game_id = ? AND status = ? AND start_at <= ? AND end_at >= ?
		 ORDER BY id DESC`, gameID, GiftPackStatusPublished, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GiftPack
	for rows.Next() {
		var p GiftPack
		if err := rows.Scan(scanGiftPack(&p)...); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// ImportCodes bulk-imports code inventory (duplicate codes ignored; returns
// added/duplicate counts). RowsAffected of INSERT OR IGNORE / INSERT IGNORE:
// both SQLite and MySQL return 0 for ignored duplicate rows, so n==1 means
// newly added.
func (m *GiftPackModel) ImportCodes(packID int64, codes []string) (int, int, error) {
	ok, dup := 0, 0
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		res, err := m.db.Exec(
			`INSERT OR IGNORE INTO gift_pack_codes (pack_id, code, status, created_at) VALUES (?, ?, ?, ?)`,
			packID, c, CodeStatusAvailable, nowUTC())
		if err != nil {
			if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
				res, err = m.db.Exec(
					`INSERT IGNORE INTO gift_pack_codes (pack_id, code, status, created_at) VALUES (?, ?, ?, ?)`,
					packID, c, CodeStatusAvailable, nowUTC())
			}
			if err != nil {
				return ok, dup, err
			}
		}
		if n, _ := res.RowsAffected(); n == 1 {
			ok++
		} else {
			dup++
		}
	}
	return ok, dup, nil
}

// ListCodes lists the code inventory (filterable by status, bounded to 500).
func (m *GiftPackModel) ListCodes(packID int64, status string, limit int) ([]*GiftPackCode, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	where, args := []string{"pack_id = ?"}, []any{packID}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	rows, err := m.db.Query(
		`SELECT `+giftPackCodeColumns+` FROM gift_pack_codes WHERE `+strings.Join(where, " AND ")+
			` ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GiftPackCode
	for rows.Next() {
		var c GiftPackCode
		if err := rows.Scan(scanGiftPackCode(&c)...); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// CountAvailableCodes counts available codes (player-side inventory display
// and sold-out detection).
func (m *GiftPackModel) CountAvailableCodes(packID int64) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM gift_pack_codes WHERE pack_id=? AND status=?`,
		packID, CodeStatusAvailable).Scan(&n)
	return n, err
}

// IssueCode atomically issues one available code (bound to the account and
// claim; concurrency-safe: SELECT an available code then conditional UPDATE;
// affected=0 means it was grabbed concurrently, so retry).
func (m *GiftPackModel) IssueCode(packID int64, accountID string, claimID int64, attempt int) (int64, string, error) {
	var id int64
	var code string
	err := m.db.QueryRow(
		`SELECT id, code FROM gift_pack_codes WHERE pack_id=? AND status=? ORDER BY id ASC LIMIT 1`,
		packID, CodeStatusAvailable).Scan(&id, &code)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrGiftPackCodeNotFound
	}
	if err != nil {
		return 0, "", err
	}
	res, err := m.db.Exec(
		`UPDATE gift_pack_codes SET status=?, account_id=?, claim_id=?, issued_at=? WHERE id=? AND status=?`,
		CodeStatusIssued, accountID, claimID, nowUTC(), id, CodeStatusAvailable)
	if err != nil {
		return 0, "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		if attempt < 3 {
			return m.IssueCode(packID, accountID, claimID, attempt+1)
		}
		return 0, "", ErrGiftPackCodeNotFound
	}
	return id, code, nil
}

// ReleaseCode releases a code that was issued but whose claim failed (rollback
// on concurrency/limit conflicts).
func (m *GiftPackModel) ReleaseCode(id int64) error {
	_, err := m.db.Exec(
		`UPDATE gift_pack_codes SET status=?, account_id='', claim_id=0, issued_at='' WHERE id=? AND status=?`,
		CodeStatusAvailable, id, CodeStatusIssued)
	return err
}

// MarkCodeUsed is the game-server redemption callback: issued -> used
// (records the redemption fact).
func (m *GiftPackModel) MarkCodeUsed(codeID int64) error {
	res, err := m.db.Exec(
		`UPDATE gift_pack_codes SET status=?, used_at=? WHERE id=? AND status=?`,
		CodeStatusUsed, nowUTC(), codeID, CodeStatusIssued)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrGiftPackCodeNotFound
	}
	return nil
}

func (m *GiftPackModel) GetCode(id int64) (*GiftPackCode, error) {
	var c GiftPackCode
	err := m.db.QueryRow(`SELECT `+giftPackCodeColumns+` FROM gift_pack_codes WHERE id=?`, id).
		Scan(scanGiftPackCode(&c)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGiftPackCodeNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CountClaims counts how many times this account has claimed this pack
// (consumes the per-user claim limit).
func (m *GiftPackModel) CountClaims(packID int64, accountID string) (int64, error) {
	var n int64
	err := m.db.QueryRow(
		`SELECT COUNT(*) FROM gift_pack_claims WHERE pack_id=? AND account_id=?`,
		packID, accountID).Scan(&n)
	return n, err
}

// GetClaimByRequest queries the idempotency anchor (resubmitting the same
// request key returns the existing claim).
func (m *GiftPackModel) GetClaimByRequest(packID int64, accountID, requestID string) (*GiftPackClaim, error) {
	var c GiftPackClaim
	err := m.db.QueryRow(
		`SELECT `+giftPackClaimColumns+` FROM gift_pack_claims WHERE pack_id=? AND account_id=? AND request_id=?`,
		packID, accountID, requestID).Scan(scanGiftPackClaim(&c)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGiftPackClaimNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// InsertClaim inserts a claim record (slot = existing count + 1; unique
// conflicts are left to the caller to handle for idempotency/claim limits).
// Backfills the auto-increment ID (for binding the issued code afterwards).
func (m *GiftPackModel) InsertClaim(c *GiftPackClaim) error {
	c.CreatedAt = nowUTC()
	res, err := m.db.Exec(
		`INSERT INTO gift_pack_claims (pack_id, account_id, game_id, server_id, role_id, code_id, claim_index, request_id, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.PackId, c.AccountId, c.GameId, c.ServerId, c.RoleId, c.CodeId,
		c.ClaimIndex, c.RequestId, c.Status, c.CreatedAt)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id > 0 {
		c.Id = id
	}
	return nil
}

// InsertClaimCapped atomically inserts a claim under the total limit:
// INSERT...SELECT with a conditional guard (inserts only when the current
// total claim count < totalLimit; check and write in one statement, so
// concurrent direct-issue packs cannot over-issue). affected=0 means the
// total limit is exhausted. The derived-table seed FROM (SELECT 1) keeps the
// same statement compatible with both the SQLite and MySQL dialects.
func (m *GiftPackModel) InsertClaimCapped(c *GiftPackClaim, totalLimit int64) error {
	c.CreatedAt = nowUTC()
	res, err := m.db.Exec(
		`INSERT INTO gift_pack_claims (pack_id, account_id, game_id, server_id, role_id, code_id, claim_index, request_id, status, created_at)
		 SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM (SELECT 1) AS seed
		 WHERE (SELECT COUNT(*) FROM gift_pack_claims WHERE pack_id=?) < ?`,
		c.PackId, c.AccountId, c.GameId, c.ServerId, c.RoleId, c.CodeId,
		c.ClaimIndex, c.RequestId, c.Status, c.CreatedAt, c.PackId, totalLimit)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrGiftPackClaimTotalReached
	}
	if id, err := res.LastInsertId(); err == nil && id > 0 {
		c.Id = id
	}
	return nil
}

// ReleaseClaim rolls back a failed claim: deletes the claim row (e.g. a code
// pack with no codes left to issue), so it does not occupy a claim slot.
func (m *GiftPackModel) ReleaseClaim(claimID int64) error {
	_, err := m.db.Exec(`DELETE FROM gift_pack_claims WHERE id=? AND status=?`, claimID, ClaimStatusClaimed)
	return err
}

// BindClaimCode binds the issued code after the claim succeeds.
func (m *GiftPackModel) BindClaimCode(claimID, codeID int64) error {
	_, err := m.db.Exec(`UPDATE gift_pack_claims SET code_id=? WHERE id=?`, codeID, claimID)
	return err
}

func (m *GiftPackModel) GetClaim(id int64) (*GiftPackClaim, error) {
	var c GiftPackClaim
	err := m.db.QueryRow(`SELECT `+giftPackClaimColumns+` FROM gift_pack_claims WHERE id=?`, id).
		Scan(scanGiftPackClaim(&c)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGiftPackClaimNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListClaimsByAccount lists the account's claim records (bounded to 100).
func (m *GiftPackModel) ListClaimsByAccount(accountID string, limit int) ([]*GiftPackClaim, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := m.db.Query(
		`SELECT `+giftPackClaimColumns+` FROM gift_pack_claims WHERE account_id=? ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit),
		accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GiftPackClaim
	for rows.Next() {
		var c GiftPackClaim
		if err := rows.Scan(scanGiftPackClaim(&c)...); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// ListClaims is the admin-side claim record list (filterable by
// pack_id/account_id, bounded to 100).
func (m *GiftPackModel) ListClaims(packID int64, accountID string, limit int) ([]*GiftPackClaim, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	where, args := []string{"1=1"}, []any{}
	if packID > 0 {
		where = append(where, "pack_id = ?")
		args = append(args, packID)
	}
	if accountID != "" {
		where = append(where, "account_id = ?")
		args = append(args, accountID)
	}
	rows, err := m.db.Query(
		`SELECT `+giftPackClaimColumns+` FROM gift_pack_claims WHERE `+strings.Join(where, " AND ")+
			` ORDER BY id DESC LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GiftPackClaim
	for rows.Next() {
		var c GiftPackClaim
		if err := rows.Scan(scanGiftPackClaim(&c)...); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}
