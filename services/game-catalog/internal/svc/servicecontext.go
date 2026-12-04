// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package svc

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/analytics"
	"github.com/tappi/tappi/services/game-catalog/internal/config"
	"github.com/tappi/tappi/services/game-catalog/internal/courierdownload"
	"github.com/tappi/tappi/services/game-catalog/internal/notify"
	"github.com/tappi/tappi/services/game-catalog/internal/store"
	"github.com/tappi/tappi/services/game-catalog/model"
	"github.com/tappi/tappi/services/game-catalog/utils"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
	"github.com/zeromicro/go-zero/core/logx"
)

type ServiceContext struct {
	Config          config.Config
	GameRepository  model.GameStore
	AdminRepository model.AdminStore
	PackageStore    *store.LocalPackageStore
	Auth            *utils.Auth
	// Notify GP-306 business notification publisher (community
	// /internal/notifications); no-op when COMMUNITY_URL is not configured.
	Notify notify.Publisher
	// AnalyticsSvc GP-402 analytics fact delivery client (data-panel
	// /internal/events); no-op when DATA_PANEL_URL is not configured.
	AnalyticsSvc analytics.Client
	// AnalyticsRelay GP-402 outbox redelivery loop; nil = DATA_PANEL_URL not
	// configured (no-op, not started).
	AnalyticsRelay *analytics.Relay
	// AnalyticsOutbox GP-402 local compensation queue for fact events (table always
	// created; no rows written while disabled).
	AnalyticsOutbox *model.AnalyticsOutboxModel
	// NotifyRelay GP-306/401 business notification outbox redelivery loop; nil =
	// COMMUNITY_URL not configured (no-op, not started).
	NotifyRelay *notify.Relay
	// NotifyOutbox GP-306/401 business notification local compensation queue (table
	// always created; no rows written while disabled).
	NotifyOutbox *model.NotifyOutboxModel
	// CourierDownload GP-002 download capability query (controlled package download
	// gate); nil = COURIER_ADAPTER_URL not configured (no-op, not gated).
	CourierDownload *courierdownload.Client
}

func NewServiceContext(c config.Config) *ServiceContext {
	// GP-004 production hardening: JWT secret startup guard. An empty secret
	// refuses to start; the built-in demo secret (visible in source, can forge any
	// user's token) logs a loud warning and must be overridden with JWT_SECRET
	// outside local development.
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err.Error())
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Errorf("using the built-in demo JWT secret: it must be overridden with the JWT_SECRET env var outside local development, otherwise anyone can forge login tokens")
	}

	// DSN containing file: or .db → SQLite (dev/test), otherwise MySQL (same probe
	// as user-service.NewServiceContext).
	var db *sql.DB
	var err error

	dataSource := c.MySQL.DataSource
	if strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db") {
		dataSource = ensureSQLiteDir(dataSource)
		db, err = sql.Open("sqlite3", dataSource)
		// SQLite single writer: a single connection serializes all access,
		// preventing concurrent writes from hitting SQLITE_BUSY (P1-3 fix); MySQL
		// uses the connection pool for concurrency (InnoDB row locks).
		if err == nil {
			db.SetMaxOpenConns(1)
		}
	} else {
		db, err = sql.Open("mysql", dataSource)
	}
	if err != nil {
		panic(fmt.Sprintf("connect database failed: %v", err))
	}

	// Startup connectivity check; terminate fast on failure
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}

	gameModel := model.NewGameModel(db)
	adminModel := model.NewAdminModel(db)

	// Create tables + seed empty tables with embedded data (first boot initializes
	// the demo catalog)
	if err := gameModel.CreateGamesTable(); err != nil {
		panic(fmt.Sprintf("create games table failed: %v", err))
	}
	if err := gameModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("initialize game seed data failed: %v", err))
	}
	// Ops admin tables (GP-103: roles / ownership / review submission / versions /
	// audit)
	if err := adminModel.CreateAdminTables(); err != nil {
		panic(fmt.Sprintf("create admin tables failed: %v", err))
	}
	// Bootstrap admins: configured account ids (comma separated) are idempotently
	// written as platform_admin
	for _, raw := range strings.Split(c.Auth.AdminUserIds, ",") {
		uid, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || uid <= 0 {
			continue
		}
		if err := adminModel.SetRole(uid, model.RolePlatformAdmin, 0); err != nil {
			panic(fmt.Sprintf("bootstrap admin role failed (user %d): %v", uid, err))
		}
	}

	// Package store (GP-105): keep nil when the directory is not configured (test
	// assembly); upload/download endpoints reject with "package store not
	// configured" instead of panicking.
	var packageStore *store.LocalPackageStore
	if c.Package.Dir != "" {
		ps, err := store.NewLocalPackageStore(c.Package.Dir)
		if err != nil {
			panic(fmt.Sprintf("initialize package store failed: %v", err))
		}
		packageStore = ps
	}

	// GP-402 analytics fact delivery (DATA_PANEL_URL not configured = no-op):
	// failures are first persisted to the outbox (idempotent persistence) and the
	// Relay redelivers on a schedule; the outbox table is always created (no
	// migration needed when the data panel is deployed later), no rows written
	// while disabled.
	analyticsOutbox := model.NewAnalyticsOutboxModel(db)
	if err := analyticsOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create analytics outbox tables: %v", err))
	}
	analyticsClient := analytics.NewClient(c.Analytics.BaseURL, c.Analytics.Token, c.Analytics.Timeout,
		analyticsOutbox)
	analyticsRelay := analytics.NewRelay(analyticsOutbox, analyticsClient,
		time.Second*time.Duration(c.Analytics.OutboxIntervalSeconds),
		int(c.Analytics.OutboxMaxAttempts),
		time.Hour*time.Duration(c.Analytics.OutboxRetentionHours))

	// GP-306/401 business notification delivery (COMMUNITY_URL not configured =
	// no-op): failures are first persisted to the outbox (idempotent persistence)
	// and the Relay redelivers on a schedule; the outbox table is always created
	// (no migration needed when community is deployed later), no rows written
	// while disabled. Redelivery safety is guaranteed by the community-side
	// UNIQUE(user_id, actor_id, type, target_id) dedup.
	notifyOutbox := model.NewNotifyOutboxModel(db)
	if err := notifyOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create notify outbox tables: %v", err))
	}
	notifyPublisher := notify.NewPublisher(c.Notify.Url, c.Notify.Token, notifyOutbox)
	notifyRelay := notify.NewRelay(notifyOutbox, notifyPublisher,
		time.Second*time.Duration(c.Notify.OutboxIntervalSeconds),
		int(c.Notify.OutboxMaxAttempts),
		time.Hour*time.Duration(c.Notify.OutboxRetentionHours))

	// GP-002 download capability query (COURIER_ADAPTER_URL not configured = nil
	// no-op). Token reuses Internal.Token (shared INTERNAL_TOKEN, same as payments).
	courierDownload := courierdownload.NewClient(c.CourierAdapter.BaseURL, c.Internal.Token,
		time.Millisecond*time.Duration(c.CourierAdapter.Timeout))

	return &ServiceContext{
		Config:          c,
		GameRepository:  gameModel,
		AdminRepository: adminModel,
		PackageStore:    packageStore,
		Auth:            utils.NewAuth(c.Auth.JWTSecret),
		Notify:          notifyPublisher,
		AnalyticsSvc:    analyticsClient,
		AnalyticsRelay:  analyticsRelay,
		AnalyticsOutbox: analyticsOutbox,
		NotifyRelay:     notifyRelay,
		NotifyOutbox:    notifyOutbox,
		CourierDownload: courierDownload,
	}
}

// ensureSQLiteDir pre-creates the parent directory for SQLite file DSNs;
// in-memory and path-less DSNs are returned as-is. Directory creation failures
// are not reported here; the subsequent Ping surfaces the real cause.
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
