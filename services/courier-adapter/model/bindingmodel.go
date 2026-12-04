package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// Binding statuses (mirroring the Courier account lifecycle, integration
// design §1.2).
const (
	BindingActive        = "ACTIVE"
	BindingUnbound       = "UNBOUND"
	BindingPendingDelete = "PENDING_DELETE"
)

var ErrBindingNotFound = errors.New("platform courier binding not found")

// Binding one platform user ↔ one Courier company-level account (one to
// one). courier_secret_enc holds the AES-GCM ciphertext of the delegation
// login random password (never stored in plaintext).
type Binding struct {
	SpawnUserID      int64
	CourierAccountID string
	CourierEmail     string
	SecretEnc        string
	Status           string
	BindMethod       string
	BoundAt          string
	UnboundAt        string
	CreatedAt        string
	UpdatedAt        string
}

type BindingModel struct {
	db *sql.DB
}

func NewBindingModel(db *sql.DB) *BindingModel {
	return &BindingModel{db: db}
}

// GetByUser reads the valid binding. UNBOUND (deletion terminal state) rows
// are kept only for audit traceability and are treated as unbound
// semantically: otherwise a deleted user would be blocked from autoBind
// recreation and delegation login against an already-deleted Courier account
// would 502 forever (reproduced in the 2026-11-26 live walkthrough).
func (m *BindingModel) GetByUser(userID int64) (*Binding, error) {
	row := m.db.QueryRow(
		`SELECT spawn_user_id, courier_account_id, courier_email, courier_secret_enc,
		        status, bind_method, bound_at, unbound_at, created_at, updated_at
		 FROM platform_courier_binding WHERE spawn_user_id = ? AND status <> ?`,
		userID, BindingUnbound)
	return scanBinding(row)
}

// GetByCourierAccount looks up by Courier account (a defensive read behind
// the unique key constraint); same rule as GetByUser: an UNBOUND terminal
// state does not count as bound.
func (m *BindingModel) GetByCourierAccount(accountID string) (*Binding, error) {
	row := m.db.QueryRow(
		`SELECT spawn_user_id, courier_account_id, courier_email, courier_secret_enc,
		        status, bind_method, bound_at, unbound_at, created_at, updated_at
		 FROM platform_courier_binding WHERE courier_account_id = ? AND status <> ?`,
		accountID, BindingUnbound)
	return scanBinding(row)
}

func scanBinding(row *sql.Row) (*Binding, error) {
	var b Binding
	if err := row.Scan(&b.SpawnUserID, &b.CourierAccountID, &b.CourierEmail, &b.SecretEnc,
		&b.Status, &b.BindMethod, &b.BoundAt, &b.UnboundAt, &b.CreatedAt, &b.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrBindingNotFound
		}
		return nil, err
	}
	return &b, nil
}

// Create the first binding (auto/ex explicit).
func (m *BindingModel) Create(b *Binding) error {
	now := nowStr()
	if b.Status == "" {
		b.Status = BindingActive
	}
	if b.BindMethod == "" {
		b.BindMethod = "auto"
	}
	b.BoundAt, b.CreatedAt, b.UpdatedAt = now, now, now
	_, err := m.db.Exec(
		`INSERT INTO platform_courier_binding
		 (spawn_user_id, courier_account_id, courier_email, courier_secret_enc,
		  status, bind_method, bound_at, unbound_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?)`,
		b.SpawnUserID, b.CourierAccountID, b.CourierEmail, b.SecretEnc,
		b.Status, b.BindMethod, b.BoundAt, b.CreatedAt, b.UpdatedAt)
	return err
}

// Save persists the binding: the first bind INSERTs; an existing UNBOUND
// terminal row (re-entering the game after deletion) is revived in place as a
// new binding — spawn_user_id is the primary key, so a straight Create would
// collide with it, and the slot must be reused (the history trail lives in
// adapter_audit_logs; the row table only holds the current state).
// created_at keeps the first bind time (the row birthday); bound_at/
// unbound_at are refreshed for this binding.
func (m *BindingModel) Save(b *Binding) error {
	now := nowStr()
	if b.Status == "" {
		b.Status = BindingActive
	}
	if b.BindMethod == "" {
		b.BindMethod = "auto"
	}
	res, err := m.db.Exec(
		`UPDATE platform_courier_binding
		 SET courier_account_id = ?, courier_email = ?, courier_secret_enc = ?,
		     status = ?, bind_method = ?, bound_at = ?, unbound_at = '', updated_at = ?
		 WHERE spawn_user_id = ? AND status = ?`,
		b.CourierAccountID, b.CourierEmail, b.SecretEnc,
		b.Status, b.BindMethod, now, now, b.SpawnUserID, BindingUnbound)
	if err != nil {
		return err
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n > 0 {
		b.BoundAt, b.UpdatedAt = now, now
		return nil
	}
	return m.Create(b)
}

// UpdateStatus drives the status transitions (deletion accepted →
// PENDING_DELETE; withdrawn → ACTIVE; terminal deletion → UNBOUND with
// unbound_at recorded).
func (m *BindingModel) UpdateStatus(userID int64, status string) error {
	var unbound string
	if status == BindingUnbound {
		unbound = nowStr()
	}
	res, err := m.db.Exec(
		`UPDATE platform_courier_binding
		 SET status = ?, unbound_at = ?, updated_at = ?
		 WHERE spawn_user_id = ?`,
		status, unbound, nowStr(), userID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBindingNotFound
	}
	return nil
}

// --- Credential encryption (AES-GCM; key = SHA-256(config key ‖ fixed
// domain string) 32B. What is protected is the adapter's own random
// password, and domain separation avoids key collisions with other uses) ---

var credKDFDomain = []byte("spawn-courier-adapter-cred-v1")

func deriveKey(configKey string) []byte {
	h := sha256.New()
	_, _ = h.Write([]byte(configKey))
	_, _ = h.Write(credKDFDomain)
	return h.Sum(nil)
}

// EncryptSecret encrypts the delegation login random password.
func EncryptSecret(configKey, plaintext string) (string, error) {
	block, err := aes.NewCipher(deriveKey(configKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret restores the delegation login random password.
func DecryptSecret(configKey, sealed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", fmt.Errorf("decode secret: %w", err)
	}
	block, err := aes.NewCipher(deriveKey(configKey))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("open secret: %w", err)
	}
	return string(plain), nil
}

// GenerateAppPassword generates the delegation login random password (24B →
// 32 base64url characters, satisfying the Courier contract of 8–128
// characters; the plaintext only briefly exists in memory before
// encryption).
func GenerateAppPassword() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
