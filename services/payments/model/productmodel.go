package model

// GP-202 server-side product configuration (sku/price tables): order
// placement sends only the skuId, and amount/currency always come from the
// server-side price (payment.md v1.1 security boundary 1). Products belong
// to a game and a partner (merchant attribution); cross-game/cross-vendor
// overreach is checked in the logic layer.

import (
	"database/sql"
	"errors"
	"strings"
)

// Four forms (payment.md v1.1): direct purchase / account wallet /
// game wallet / external payment.
const (
	FormDirectPurchase = "DIRECT_PURCHASE"
	FormAccountWallet  = "ACCOUNT_WALLET"
	FormGameWallet     = "GAME_WALLET"
	FormExternalPay    = "EXTERNAL_PAYMENT"
)

var (
	ErrProductNotFound = errors.New("product not found")
	ErrProductExists   = errors.New("product id already exists")
)

// Product is the server-side product configuration (price table entry
// projection + merchant attribution).
type Product struct {
	Id          string `json:"id"`         // integrator-defined SKU identifier (server-side primary key)
	ProductId   string `json:"product_id"` // delivery target (item/currency pack ID)
	Form        string `json:"form"`       // one of the four forms
	AmountCents int64  `json:"amount_cents"`
	// BaseQuantity is the base purchased content quantity (e.g. 100 game
	// coins; the base amount GP-302 multiplies for bonuses, fixed from
	// server-side configuration with the order facts, not client-reported).
	BaseQuantity int64  `json:"base_quantity"`
	Currency     string `json:"currency"`   // ISO 4217, e.g. CNY
	GameId       string `json:"game_id"`    // owning game (scope)
	PartnerId    int64  `json:"partner_id"` // merchant (partner) attribution
	Enabled      bool   `json:"enabled"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

const productColumns = "id, product_id, form, amount_cents, base_quantity, currency, game_id, partner_id, enabled, created_at, updated_at"

func scanProduct(p *Product) []any {
	return []any{&p.Id, &p.ProductId, &p.Form, &p.AmountCents, &p.BaseQuantity,
		&p.Currency, &p.GameId, &p.PartnerId, &p.Enabled, &p.CreatedAt, &p.UpdatedAt}
}

func (m *ProductModel) CreateTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS payment_products (
				id VARCHAR(64) PRIMARY KEY,
				product_id VARCHAR(128) NOT NULL,
				form VARCHAR(32) NOT NULL,
				amount_cents INTEGER NOT NULL,
				base_quantity INTEGER NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				partner_id INTEGER NOT NULL DEFAULT 0,
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS payment_products (
				id VARCHAR(64) PRIMARY KEY,
				product_id VARCHAR(128) NOT NULL,
				form VARCHAR(32) NOT NULL,
				amount_cents BIGINT NOT NULL,
				base_quantity BIGINT NOT NULL DEFAULT 0,
				currency VARCHAR(8) NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				partner_id BIGINT NOT NULL DEFAULT 0,
				enabled TINYINT(1) NOT NULL DEFAULT 1,
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				KEY idx_products_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return errors.New("failed to create product table (tried both SQLite and MySQL forms)")
			}
		}
	}
	return nil
}

func (m *ProductModel) Create(p *Product) (*Product, error) {
	now := nowUTC()
	p.Enabled = true
	p.CreatedAt, p.UpdatedAt = now, now
	if _, err := m.db.Exec(
		`INSERT INTO payment_products (id, product_id, form, amount_cents, base_quantity, currency, game_id, partner_id, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Id, p.ProductId, p.Form, p.AmountCents, p.BaseQuantity, p.Currency,
		p.GameId, p.PartnerId, p.Enabled, now, now,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "Duplicate") {
			return nil, ErrProductExists
		}
		return nil, err
	}
	return p, nil
}

func (m *ProductModel) Get(id string) (*Product, error) {
	var p Product
	err := m.db.QueryRow(`SELECT `+productColumns+` FROM payment_products WHERE id = ?`, id).
		Scan(scanProduct(&p)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProductNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ListByGame lists a game's products (including disabled, for the admin
// surface); the public side uses enabledOnly.
func (m *ProductModel) ListByGame(gameID string, enabledOnly bool) ([]*Product, error) {
	q := `SELECT ` + productColumns + ` FROM payment_products WHERE game_id = ?`
	if enabledOnly {
		q += ` AND enabled = 1`
	}
	q += ` ORDER BY id ASC`
	rows, err := m.db.Query(q, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Product, 0, 8)
	for rows.Next() {
		var p Product
		if err := rows.Scan(scanProduct(&p)...); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (m *ProductModel) SetEnabled(id string, enabled bool) (*Product, error) {
	now := nowUTC()
	if _, err := m.db.Exec(
		`UPDATE payment_products SET enabled = ?, updated_at = ? WHERE id = ?`,
		enabled, now, id,
	); err != nil {
		return nil, err
	}
	return m.Get(id)
}

// ProductModel is the product configuration data access.
type ProductModel struct {
	db *sql.DB
}

func NewProductModel(db *sql.DB) *ProductModel {
	return &ProductModel{db: db}
}
