package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// Database config (a DSN containing file:/.db uses SQLite, otherwise MySQL — same detection as payments)
	MySQL struct {
		DataSource string `json:",env=DATASOURCE"`
	}

	// Platform JWT verification secret (shared with user-service)
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// GameCatalog role authority (/me): the activity config admin surface authorizes by platform role
	GameCatalog struct {
		BaseURL string `json:",default=http://localhost:8890,env=GAMECATALOG_BASE_URL"`
		Timeout int64  `json:",default=5000,env=GAMECATALOG_TIMEOUT"`
	}

	// GP-302 reward evaluation S2S secret (shared with payments; unset means fail-closed 403)
	Reward struct {
		Secret string `json:",env=PROMOTIONS_REWARD_SECRET,optional"`
	}

	// GP-306 activity message trigger: the audience comes from the game-catalog
	// reservation list and delivery goes through community in-app notifications
	// (realtime-hub remote push lives on the community side). Empty CommunityUrl
	// = no delivery, empty CatalogUrl = no audience fetch (activity publishing
	// itself is unaffected; zero dependencies for local development). Token must
	// match the INTERNAL_TOKEN of both sides.
	Notify struct {
		CommunityUrl string `json:",env=COMMUNITY_URL,optional"`
		CatalogUrl   string `json:",env=GAMECATALOG_BASE_URL,optional"`
		Token        string `json:",env=INTERNAL_TOKEN,optional"`
		// OutboxIntervalSeconds is the redelivery scan interval (default 30s).
		OutboxIntervalSeconds int64 `json:",default=30,env=COMMUNITY_NOTIFY_OUTBOX_INTERVAL_SECONDS"`
		// OutboxMaxAttempts is the retry cap (default 10; past it the row is marked dropped for the audit trail).
		OutboxMaxAttempts int64 `json:",default=10,env=COMMUNITY_NOTIFY_OUTBOX_MAX_ATTEMPTS"`
		// OutboxRetentionHours is the retention window for terminal rows (default 168h = 7 days).
		OutboxRetentionHours int64 `json:",default=168,env=COMMUNITY_NOTIFY_OUTBOX_RETENTION_HOURS"`
	}

	// GP-402 analytics fact delivery (F24): reward_granted fact events →
	// data-panel /internal/events (X-Internal-Token). Unset BaseURL = no-op, so
	// behavior is unchanged on deployments without the data panel. A failed
	// synchronous first delivery lands in the local outbox first, then the
	// periodic Relay redelivers (data-panel ingestion is idempotent by event_id).
	Analytics struct {
		BaseURL               string `json:",env=DATA_PANEL_URL,optional"`
		Token                 string `json:",env=DATA_PANEL_INTERNAL_TOKEN,optional"`
		Timeout               int64  `json:",default=3000,env=DATA_PANEL_TIMEOUT"`
		OutboxIntervalSeconds int64  `json:",default=30,env=DATA_PANEL_OUTBOX_INTERVAL_SECONDS"`
		OutboxMaxAttempts     int64  `json:",default=10,env=DATA_PANEL_OUTBOX_MAX_ATTEMPTS"`
		OutboxRetentionHours  int64  `json:",default=168,env=DATA_PANEL_OUTBOX_RETENTION_HOURS"`
	}

	// Internal guards game-server activity snapshot reads (the GP-301 runtime
	// consumption API): GET /internal/games/:gameId/activities. Empty Token =
	// always 403 (fail-closed); same value as INTERNAL_TOKEN, S2S-only and never
	// routed through the gateway.
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}
}
