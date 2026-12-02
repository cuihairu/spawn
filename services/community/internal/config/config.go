// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// MySQL database for the community service. A DSN containing file: or .db selects SQLite (dev/test),
	// otherwise MySQL (production); defaults to a local SQLite file so it runs with zero config.
	MySQL struct {
		DataSource string `json:",env=DATASOURCE,default=file:data/community.db"`
	}

	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// Moderation: an empty BlockedWords falls back to the built-in default blocklist (blocking; a hit rejects the content);
	// AdminUserIds is the moderation-admin allowlist (may view the report queue and act on reports).
	Moderation struct {
		BlockedWords []string `json:",optional"`
		AdminUserIds []int64  `json:",optional"`
	}

	// Realtime channel (realtime-hub /internal/publish): an empty Url disables WS push,
	// zero impact when the hub is not deployed; override via env vars in production.
	Realtime struct {
		Url           string `json:",env=REALTIME_HUB_URL,optional"`
		InternalToken string `json:",env=REALTIME_INTERNAL_TOKEN,optional"`
	}

	// Internal notification endpoint (GP-306 business triggers): empty token = /internal/* always 403
	// (deny by default, same fail-closed model as realtime-hub).
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}
}
