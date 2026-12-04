// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package svc

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tappi/tappi/services/data-panel/internal/config"
	"github.com/tappi/tappi/services/data-panel/internal/middleware"
	"github.com/tappi/tappi/services/data-panel/internal/model"
	"github.com/tappi/tappi/services/data-panel/utils"
	"github.com/zeromicro/go-zero/rest"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
)

type ServiceContext struct {
	Config config.Config
	Auth   rest.Middleware
	Jwt    *utils.Auth

	StatsRepo         model.PlayerStatsStore
	AnalyticsSvc      model.AnalyticsStore
	analyticsAdminIds []string
}

func NewServiceContext(c config.Config) *ServiceContext {
	jwtTool := utils.NewAuth(c.Auth.JWTSecret)

	// DSN containing file: or .db → SQLite (development/testing), otherwise MySQL (the same
	// detection as user-service / game-catalog / content-service / community).
	var db *sql.DB
	var err error

	dataSource := c.MySQL.DataSource
	if strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db") {
		dataSource = ensureSQLiteDir(dataSource)
		db, err = sql.Open("sqlite3", dataSource)
	} else {
		db, err = sql.Open("mysql", dataSource)
	}
	if err != nil {
		panic(fmt.Sprintf("connect database failed: %v", err))
	}

	// Startup connectivity check; fail fast on error
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}

	statsModel := model.NewPlayerStatsModel(db)

	// Create tables + write the embedded demo player stats into an empty table (first-start
	// initialization of the panel demo data)
	if err := statsModel.CreateTable(); err != nil {
		panic(fmt.Sprintf("failed to create player stats table: %v", err))
	}
	if err := statsModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("failed to initialize player stats seed data: %v", err))
	}

	// GP-402 analytics event domain: create the platform_events table (idempotent)
	analyticsModel := model.NewAnalyticsEventsModel(db)
	if err := analyticsModel.CreateAnalyticsTable(); err != nil {
		panic(fmt.Sprintf("failed to create platform events table: %v", err))
	}

	// GP-402 analytics allowlist: split the comma-separated string into []string (see the config comment)
	var analyticsAdminIds []string
	for _, raw := range strings.Split(c.Analytics.AdminUserIds, ",") {
		if id := strings.TrimSpace(raw); id != "" {
			analyticsAdminIds = append(analyticsAdminIds, id)
		}
	}

	return &ServiceContext{
		Config:            c,
		Auth:              middleware.NewAuthMiddleware(jwtTool).Handle,
		Jwt:               jwtTool,
		StatsRepo:         statsModel,
		AnalyticsSvc:      analyticsModel,
		analyticsAdminIds: analyticsAdminIds,
	}
}

// IsAnalyticsAdmin GP-402 analytics query permission: only users on the AdminUserIds list may
// query funnel/retention/activity effect/billing reconciliation (an empty list disables
// everything, fail-closed).
func (sc *ServiceContext) IsAnalyticsAdmin(userID string) bool {
	for _, id := range sc.analyticsAdminIds {
		if id == userID {
			return true
		}
	}
	return false
}

// ensureSQLiteDir pre-creates the parent directory for a SQLite file DSN; in-memory and
// path-less DSNs are returned unchanged. A directory-creation failure is not reported here; the
// subsequent Ping surfaces the real reason.
func ensureSQLiteDir(dsn string) string {
	path := strings.TrimPrefix(dsn, "file:")
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	if path == "" || path == ":memory:" {
		return dsn
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	return dsn
}
