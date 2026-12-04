// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// MySQL is the game catalog database. A DSN containing file: or .db goes to
	// SQLite (dev/test), otherwise it connects as MySQL (production); the default
	// is a local SQLite file so it runs with zero configuration.
	MySQL struct {
		DataSource string `json:",env=DATASOURCE,default=file:data/games.db"`
	}

	// Package storage (GP-105 controlled download): a local disk directory hosting
	// partner-uploaded channel packages, organized by version id, served only for
	// controlled distribution of published versions; production deployments must
	// mount a persistent volume and include it in backups (integration design §4).
	// When left empty, the package upload/download endpoints return 500 (not configured).
	Package struct {
		Dir string `json:",env=PACKAGE_DIR,default=data/packages"`
	}

	// Auth JWT verification config (secret shared with user-service; tokens are issued by user-service)
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`

		// AdminUserIds bootstraps admin accounts (comma-separated user-service
		// user ids, e.g. "1" or "1,2"), written into platform_roles as
		// platform_admin at startup (idempotent; first-admin bootstrap). A
		// string rather than []string: for []string on a field with no same-named
		// yaml sibling, go-zero env parsing fails with a type mismatch (expect
		// slice, actual number) and the single value "1" won't even boot.
		AdminUserIds string `json:",env=ADMIN_USER_IDS,optional"`
	}

	// GP-306 server-open reminders/version notifications: fanned out via the
	// community /internal/notifications endpoint (in-app messages + realtime-hub
	// remote push). An empty Url means no-op (notifications are neither stored
	// nor pushed, the main operation is unaffected); Token must match the
	// community INTERNAL_TOKEN. Outbox* tunes the local compensating redelivery
	// cadence (events land in the outbox for redelivery when community is briefly unreachable).
	Notify struct {
		Url   string `json:",env=COMMUNITY_URL,optional"`
		Token string `json:",env=INTERNAL_TOKEN,optional"`
		// OutboxIntervalSeconds is the redelivery scan period (default 30s).
		OutboxIntervalSeconds int64 `json:",default=30,env=COMMUNITY_OUTBOX_INTERVAL_SECONDS"`
		// OutboxMaxAttempts is the retry cap (default 10; beyond it rows are marked dropped for the record).
		OutboxMaxAttempts int64 `json:",default=10,env=COMMUNITY_OUTBOX_MAX_ATTEMPTS"`
		// OutboxRetentionHours is the retention window for terminal rows (default 168h = 7 days).
		OutboxRetentionHours int64 `json:",default=168,env=COMMUNITY_OUTBOX_RETENTION_HOURS"`
	}

	// GP-306 scheduled auto-open: periodically scans servers whose planned_open_at
	// is due and still closed, sets them open and triggers reservation reminders
	// (previously the schedule was display-only and opening required a manual
	// PATCH from the partner). Interval defaults to 60 seconds.
	OpenScan struct {
		IntervalSeconds int64 `json:",default=60,env=OPEN_SCAN_INTERVAL_SECONDS"`
	}

	// Internal guards this service's S2S endpoints (/internal/games/:id/reservation-users,
	// used by promotions to fetch activity notification audiences); an empty Token
	// = always 403 (fail-closed).
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}

	// CourierAdapter GP-002 mapping download capability query (the controlled
	// package download gate): points at the courier-adapter
	// /internal/games/:id/mapping endpoint. BaseURL unconfigured =
	// ungated (no-op, keeps existing download behavior; an unwired deployment
	// doesn't break downloads); once configured, a game without the download
	// capability is refused with 403 (fail-closed). Token reuses
	// Internal.Token (shared INTERNAL_TOKEN, same pattern as payments→courier-adapter).
	CourierAdapter struct {
		BaseURL string `json:",env=COURIER_ADAPTER_URL,optional"`
		Timeout int64  `json:",default=3000,env=COURIER_ADAPTER_TIMEOUT"`
	}

	// GP-402 analytics fact delivery (F24): download fact events → data-panel
	// /internal/events (X-Internal-Token). BaseURL unconfigured = no-op,
	// behavior unchanged on deployments without the data panel; fire-and-forget
	// never affects the main download flow.
	// Outbox* tunes the local compensating redelivery cadence (events land in
	// the outbox for redelivery when data-panel is briefly unreachable).
	Analytics struct {
		BaseURL string `json:",env=DATA_PANEL_URL,optional"`
		Token   string `json:",env=DATA_PANEL_INTERNAL_TOKEN,optional"`
		Timeout int64  `json:",default=3000,env=DATA_PANEL_TIMEOUT"`
		// OutboxIntervalSeconds is the redelivery scan period (default 30s).
		OutboxIntervalSeconds int64 `json:",default=30,env=DATA_PANEL_OUTBOX_INTERVAL_SECONDS"`
		// OutboxMaxAttempts is the retry cap (default 10; beyond it rows are marked dropped for the record).
		OutboxMaxAttempts int64 `json:",default=10,env=DATA_PANEL_OUTBOX_MAX_ATTEMPTS"`
		// OutboxRetentionHours is the retention window for terminal rows (default 168h = 7 days).
		OutboxRetentionHours int64 `json:",default=168,env=DATA_PANEL_OUTBOX_RETENTION_HOURS"`
	}

	// GP-403 channel click archiving: promo_clicks is append-only long term (one
	// row per click / download); without pruning it grows without bound. Expired
	// clicks are deleted by time window (attribution only depends on clicks within
	// the window; expired ones no longer matter to performance reporting), with a
	// capacity cap as a backstop for extreme traffic (overflow trimmed from the
	// earliest events).
	// PruneRetentionDays = 0 disables time-based pruning; PruneMaxRows = 0 disables capacity trimming.
	Promo struct {
		PruneRetentionDays int64 `json:",default=180,env=PROMO_PRUNE_RETENTION_DAYS"`
		PruneMaxRows       int64 `json:",default=1000000,env=PROMO_PRUNE_MAX_ROWS"`
		// PruneIntervalHours is the pruning scan period (default 6h; pruning is not a realtime requirement).
		PruneIntervalHours int64 `json:",default=6,env=PROMO_PRUNE_INTERVAL_HOURS"`
	}
}
