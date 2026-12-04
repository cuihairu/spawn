package svc

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/courier"
	"github.com/tappi/tappi/services/courier-adapter/internal/config"
	"github.com/tappi/tappi/services/courier-adapter/internal/playeract"
	"github.com/tappi/tappi/services/courier-adapter/internal/ticket"
	"github.com/tappi/tappi/services/courier-adapter/model"
	"github.com/tappi/tappi/services/courier-adapter/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type ServiceContext struct {
	Config   config.Config
	Auth     *utils.Auth
	Courier  *courier.Client
	Mappings *model.MappingModel
	Bindings *model.BindingModel
	Audits   *model.AuditModel
	Tickets  *ticket.Store
	DB       *sql.DB
	// ActivityReport GP-303 backflow decision source report (a successful game
	// session issue = account × game activity fact → promotions); nil =
	// PROMOTIONS_URL not configured (no-op).
	ActivityReport *playeract.Reporter
	// ActivityRelay GP-303 player activity report outbox re-dispatch loop;
	// nil = not configured (not started).
	ActivityRelay *playeract.Relay
	// ActivityOutbox GP-303 player activity report outbox (the table is
	// always created; no rows are written while it is not enabled).
	ActivityOutbox *model.ActivityOutboxModel
}

func NewServiceContext(c config.Config) *ServiceContext {
	// Startup guards (GP-004 convention): an empty secret refuses to start, and
	// the built-in demo value logs a loud warning.
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err.Error())
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Errorf("using the built-in demo JWT secret: outside local development it must be overridden by the JWT_SECRET environment variable, otherwise anyone can forge login tokens")
	}
	if err := utils.ValidateCredentialKey(c.Credential.Key); err != nil {
		panic(err.Error())
	}
	if c.Credential.Key == utils.WellKnownDevCredentialKey {
		logx.Errorf("using the built-in demo credential encryption key: outside local development it must be overridden by the CREDENTIAL_KEY environment variable")
	}

	db, err := model.Open(c.MySQL.DataSource)
	if err != nil {
		panic(fmt.Sprintf("connect database failed: %v", err))
	}
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}
	if err := model.CreateTables(db); err != nil {
		panic(fmt.Sprintf("create tables failed: %v", err))
	}

	// GP-303 player activity report outbox (always created, so a later
	// deployment wiring the promotion service needs no migration; while
	// disabled no rows are written and the Relay returns nil so no scan
	// starts).
	activityOutbox := model.NewActivityOutboxModel(db)
	if err := activityOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create player activity outbox table failed: %v", err))
	}
	activityReporter := playeract.NewReporter(c.Promotions.BaseURL, c.Promotions.InternalToken, c.Promotions.Timeout, activityOutbox)
	activityRelay := playeract.NewRelay(activityOutbox, playeract.NewClient(c.Promotions.BaseURL, c.Promotions.InternalToken, c.Promotions.Timeout),
		time.Second*time.Duration(c.Promotions.OutboxIntervalSeconds),
		int(c.Promotions.OutboxMaxAttempts),
		time.Hour*time.Duration(c.Promotions.OutboxRetentionHours))

	courierClient, err := courier.NewClient(c.Courier.BaseURL, msDuration(c.Courier.Timeout))
	if err != nil {
		panic(fmt.Sprintf("initialize Courier client failed: %v", err))
	}

	return &ServiceContext{
		Config:   c,
		Auth:     utils.NewAuth(c.Auth.JWTSecret),
		Courier:  courierClient,
		Mappings: model.NewMappingModel(db),
		Bindings: model.NewBindingModel(db),
		Audits:   model.NewAuditModel(db),
		// TTLSeconds is in seconds (same convention as the config comments) —
		// it once wrongly went through msDuration, treating 120s as 120ms,
		// so tickets expired right after issuing and redemption always
		// 404'd (verified in the 2026-11-26 live walkthrough).
		Tickets:        ticket.NewStore(time.Second * time.Duration(c.Ticket.TTLSeconds)),
		DB:             db,
		ActivityReport: activityReporter,
		ActivityRelay:  activityRelay,
		ActivityOutbox: activityOutbox,
	}
}

func msDuration(ms int64) time.Duration {
	if ms <= 0 {
		ms = 5000
	}
	return time.Millisecond * time.Duration(ms)
}
