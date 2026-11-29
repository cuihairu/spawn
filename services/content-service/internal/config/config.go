// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// MySQL content-service database. DSNs containing file: or .db use SQLite
	// (dev/test); otherwise MySQL (production). Defaults to a local SQLite file
	// so the service runs with zero configuration.
	MySQL struct {
		DataSource string `json:",env=DATASOURCE,default=file:data/content.db"`
	}

	// JWT configuration
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// External service configuration
	Services struct {
		GameCatalog struct {
			BaseURL string `json:",default=http://localhost:8890,env=GAMECATALOG_BASE_URL"`
			Timeout int64  `json:",default=5000,env=GAMECATALOG_TIMEOUT"` // milliseconds
		}
	}
}
