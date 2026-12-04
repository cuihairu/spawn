// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// MySQL data-panel service database. When the DSN contains file: or .db, use SQLite (dev/test);
	// otherwise connect via MySQL (production); defaults to a local SQLite file, runnable with zero config.
	MySQL struct {
		DataSource string `json:",env=DATASOURCE,default=file:data/stats.db"`
	}

	// Auth JWT validation config (shares the secret with user-service; tokens are issued by user-service)
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// Internal S2S ingestion token (GP-402): /internal/events event ingestion performs strict
	// X-Internal-Token comparison; when the token is empty (including unconfigured),
	// the ingestion endpoint rejects everything (fail-closed, no default token).
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}

	// Analytics query permissions (GP-402): funnel/retention/activity effect/reconciliation
	// are only open to users in the AdminUserIds allowlist (same as community Moderation.AdminUserIds).
	// The allowlist is a comma-separated string ("1" or "1,2"). Uses string rather than []string: go-zero
	// reports a type mismatch when parsing env into []string with no same-named yaml field
	// (expect slice, actual number), so a single value "1" fails to start (same as game-catalog Auth.AdminUserIds).
	Analytics struct {
		AdminUserIds string `json:",env=ADMIN_USER_IDS,optional"`
	}

	// GameCatalog role authority (GP-404 partner self-service data plane): partner self-service
	// endpoints determine role and partner ownership via game-catalog GET /me (single source of
	// truth, no copying of role data). When BaseURL is unconfigured the endpoints fail closed entirely (502).
	GameCatalog struct {
		BaseURL string `json:",optional,env=GAMECATALOG_BASE_URL"`
		Timeout int64  `json:",default=5000,optional,env=GAMECATALOG_TIMEOUT"`
	}
}
