package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// Database config (a DSN containing file:/.db goes to SQLite, otherwise
	// MySQL; same detection convention as game-catalog)
	MySQL struct {
		DataSource string `json:",env=DATASOURCE"`
	}

	// Platform JWT verification secret (shared with user-service)
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// Courier gateway base URL (contract frozen: scope v1 / auth v1.1, read-only,
	// not forked)
	Courier struct {
		BaseURL string `json:",default=http://localhost:8080,env=COURIER_GATEWAY_URL"`
		Timeout int64  `json:",default=5000,env=COURIER_TIMEOUT"`
	}

	// Credential bound-credential encryption secret: the delegated-login random
	// password is stored AES-GCM encrypted, never in plaintext (onboarding
	// design §1.3). Production must override this explicitly.
	Credential struct {
		Key string `json:",env=CREDENTIAL_KEY"`
	}

	// GameCatalog role authority (/me): admin-side operations such as mapping
	// management are allowed through by platform role
	GameCatalog struct {
		BaseURL string `json:",default=http://localhost:8890,env=GAMECATALOG_BASE_URL"`
		Timeout int64  `json:",default=5000,env=GAMECATALOG_TIMEOUT"`
	}

	// UserService platform user profile (used to read the bound email; the email
	// is only visible to its owner, so the caller's own token is passed through)
	UserService struct {
		BaseURL string `json:",default=http://localhost:8888,env=USER_SERVICE_URL"`
		Timeout int64  `json:",default=5000,env=USER_SERVICE_TIMEOUT"`
	}

	// Payments order fact authority (GP-307 after-sales ticket orderId
	// ownership hard check): verifies via GET /internal/orders/:orderId
	// (X-Internal-Token) that the order belongs to the current user/game. A
	// missing Token or unreachable upstream fails open, keeping the hygienic
	// pass-through (the check is an added fact, it does not block ticket
	// creation); an order that clearly does not belong to the user/game -> 400.
	Payments struct {
		BaseURL       string `json:",default=http://localhost:8898,env=PAYMENTS_URL"`
		InternalToken string `json:",env=INTERNAL_TOKEN,optional"`
		Timeout       int64  `json:",default=3000,env=PAYMENTS_TIMEOUT"`
	}

	// Ticket launch ticket TTL (seconds): short-lived, single-use, expires on
	// restart (not persisted)
	Ticket struct {
		TTLSeconds int64 `json:",default=120"`
	}

	// Promotions GP-303 reflow decision source report (a successful game
	// session issuance = an account x game player activity fact -> promotions
	// /internal/player-activity). An empty BaseURL means the promotions service
	// is not wired (no-op, no report is sent, the game session main flow is
	// unaffected); Token carries the same value as promotions' INTERNAL_TOKEN.
	Promotions struct {
		BaseURL               string `json:",env=PROMOTIONS_URL,optional"`
		InternalToken         string `json:",env=INTERNAL_TOKEN,optional"`
		Timeout               int64  `json:",default=3000,env=PROMOTIONS_TIMEOUT"`
		OutboxIntervalSeconds int64  `json:",default=30,env=PROMOTIONS_OUTBOX_INTERVAL_SECONDS"`
		OutboxMaxAttempts     int64  `json:",default=10,env=PROMOTIONS_OUTBOX_MAX_ATTEMPTS"`
		OutboxRetentionHours  int64  `json:",default=168,env=PROMOTIONS_OUTBOX_RETENTION_HOURS"`
	}

	// Internal guard for this service's S2S endpoint (GET /internal/games/:id/
	// mapping, letting payments resolve spawn_game_id -> courier scope, GP-202
	// integration gap). The token carries the same value as each caller's
	// INTERNAL_TOKEN; empty = always 403 (fail-closed).
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}
}
