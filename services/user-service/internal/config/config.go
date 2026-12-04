// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// Database configuration.
	MySQL struct {
		DataSource string `json:",env=DATASOURCE"`
	}

	// JWT configuration.
	Auth struct {
		JWTSecret   string `json:",env=JWT_SECRET"`
		TokenExpire int64  `json:",default=7"` // token lifetime in days
	}

	Services struct {
		GameCatalog struct {
			BaseURL string `json:",default=http://localhost:8890,env=GAMECATALOG_BASE_URL"`
			Timeout int64  `json:",default=5000,env=GAMECATALOG_TIMEOUT"` // milliseconds
			// InternalToken GP-403 promo attribution S2S (X-Internal-Token for
			// game-catalog /internal/promo/clicks/:id/resolve); empty = click
			// resolution returns 403 and registration is treated as organic
			// traffic (attribution never blocks registration).
			InternalToken string `json:",env=GAMECATALOG_INTERNAL_TOKEN,optional"`
		}
	}

	// GP-402 analytics fact delivery (F24): register/login fact events →
	// data-panel /internal/events. Empty BaseURL = no-op (behavior is
	// unchanged when the data panel is not deployed).
	Analytics struct {
		BaseURL               string `json:",env=DATA_PANEL_URL,optional"`
		Token                 string `json:",env=DATA_PANEL_INTERNAL_TOKEN,optional"`
		Timeout               int64  `json:",default=3000,env=DATA_PANEL_TIMEOUT"`
		OutboxIntervalSeconds int64  `json:",default=30,env=DATA_PANEL_OUTBOX_INTERVAL_SECONDS"`
		OutboxMaxAttempts     int64  `json:",default=10,env=DATA_PANEL_OUTBOX_MAX_ATTEMPTS"`
		OutboxRetentionHours  int64  `json:",default=168,env=DATA_PANEL_OUTBOX_RETENTION_HOURS"`
	}

	// GP-403 promo attribution compensation: when registration carries a
	// click_id, the promo channel is resolved against game-catalog (S2S
	// /internal/promo/clicks/:id/resolve). The former synchronous HTTP dropped
	// attribution on failure (game-catalog briefly unreachable); now the
	// attribution intent is first persisted to an outbox (idempotently), failed
	// rows stay pending and are re-delivered by the Relay; re-delivery anchors
	// on the original registered_at for the decision and writes user back
	// idempotently (one attribution per click). Outbox* tunes the local
	// compensating relay cadence.
	PromoAttr struct {
		// OutboxIntervalSeconds relay scan period (default 30s).
		OutboxIntervalSeconds int64 `json:",default=30,env=PROMO_ATTR_OUTBOX_INTERVAL_SECONDS"`
		// OutboxMaxAttempts retry cap (default 10; exceeded rows are marked dropped for audit).
		OutboxMaxAttempts int64 `json:",default=10,env=PROMO_ATTR_OUTBOX_MAX_ATTEMPTS"`
		// OutboxRetentionHours retention window for terminal rows (default 168h = 7 days).
		OutboxRetentionHours int64 `json:",default=168,env=PROMO_ATTR_OUTBOX_RETENTION_HOURS"`
	}
}
