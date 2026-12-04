// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package svc

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/tappi/tappi/services/user-service/internal/analytics"
	"github.com/tappi/tappi/services/user-service/internal/config"
	"github.com/tappi/tappi/services/user-service/internal/integration"
	"github.com/tappi/tappi/services/user-service/internal/promoattr"
	"github.com/tappi/tappi/services/user-service/model"
	"github.com/tappi/tappi/services/user-service/utils"
	"github.com/zeromicro/go-zero/core/logx"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
)

type ServiceContext struct {
	Config            config.Config
	DB                *sql.DB
	UserModel         model.UserStore
	Auth              *utils.Auth
	GameCatalogClient *integration.GameCatalogClient
	// AnalyticsSvc GP-402 fact-event delivery port for business analytics
	// (data-panel /internal/events); no-op when DATA_PANEL_URL is unset.
	AnalyticsSvc analytics.Client
	// AnalyticsRelay GP-402 outbox retry loop; nil = DATA_PANEL_URL unset
	// (no-op, no scanner started).
	AnalyticsRelay *analytics.Relay
	// AnalyticsOutbox GP-402 fact-event outbox (tables always created; no
	// rows written while disabled).
	AnalyticsOutbox *model.AnalyticsOutboxModel
	// PromoAttrRelay GP-403 channel-attribution outbox retry loop.
	PromoAttrRelay *promoattr.Relay
	// PromoAttrOutbox GP-403 channel-attribution intent outbox (tables always
	// created; no rows written without a click_id).
	PromoAttrOutbox *model.PromoAttrOutboxModel
}

func NewServiceContext(c config.Config) *ServiceContext {
	// JWT secret startup guard: an empty secret refuses to start; the built-in
	// demo secret is loudly warned about (it is visible in source and could be
	// used to forge any user's token).
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err.Error())
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Errorf("using the built-in demo JWT secret: it must be overridden with the JWT_SECRET env var outside local development, otherwise anyone can forge login tokens")
	}

	// Detect the database type and connect
	var db *sql.DB
	var err error

	dataSource := c.MySQL.DataSource
	if strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db") {
		// SQLite database
		db, err = sql.Open("sqlite3", dataSource)
	} else {
		// MySQL database
		db, err = sql.Open("mysql", dataSource)
	}

	if err != nil {
		panic(fmt.Sprintf("failed to connect to database: %v", err))
	}

	// Test the database connection
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}

	// Create the user model
	userModel := model.NewUserModel(db)

	// Create the auth helper
	auth := utils.NewAuth(c.Auth.JWTSecret, time.Duration(c.Auth.TokenExpire)*24*time.Hour)

	timeout := time.Duration(c.Services.GameCatalog.Timeout) * time.Millisecond
	gameClient := integration.NewGameCatalogClient(c.Services.GameCatalog.BaseURL, timeout)
	// GP-403 channel-attribution S2S token (empty = click resolution is
	// treated as unauthorized and attribution degrades to organic traffic)
	if c.Services.GameCatalog.InternalToken != "" {
		gameClient.SetInternalToken(c.Services.GameCatalog.InternalToken)
	}

	// Create the users table (dev environments)
	if err := userModel.CreateUsersTable(); err != nil {
		panic(fmt.Sprintf("failed to create users table: %v", err))
	}

	// GP-402 business analytics fact delivery (no-op when DATA_PANEL_URL is
	// unset): failures land in the outbox first (idempotent persistence) and
	// the Relay retries on a schedule; the outbox tables are always created
	// (no migration needed when the data panel is deployed later), and no
	// rows are written while disabled.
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

	// GP-403 channel-attribution compensation: attribution intents land in
	// the outbox first, so failures stay pending for the Relay to retry when
	// game-catalog is briefly unreachable (retries re-check against the
	// original registered_at and the user_id write-back is idempotent); the
	// outbox tables are always created, and no rows are written for
	// registrations without a click_id.
	promoAttrOutbox := model.NewPromoAttrOutboxModel(db)
	if err := promoAttrOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create promo attr outbox tables: %v", err))
	}
	promoAttrRelay := promoattr.NewRelay(promoAttrOutbox, gameClient,
		time.Second*time.Duration(c.PromoAttr.OutboxIntervalSeconds),
		int(c.PromoAttr.OutboxMaxAttempts),
		time.Hour*time.Duration(c.PromoAttr.OutboxRetentionHours))

	return &ServiceContext{
		Config:            c,
		DB:                db,
		UserModel:         userModel,
		Auth:              auth,
		GameCatalogClient: gameClient,
		AnalyticsSvc:      analyticsClient,
		AnalyticsRelay:    analyticsRelay,
		AnalyticsOutbox:   analyticsOutbox,
		PromoAttrRelay:    promoAttrRelay,
		PromoAttrOutbox:   promoAttrOutbox,
	}
}
