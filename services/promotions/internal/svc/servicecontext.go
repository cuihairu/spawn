package svc

import (
	"fmt"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/analytics"
	"github.com/tappi/tappi/services/promotions/internal/config"
	"github.com/tappi/tappi/services/promotions/internal/notify"
	"github.com/tappi/tappi/services/promotions/model"
	"github.com/tappi/tappi/services/promotions/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type ServiceContext struct {
	Config     config.Config
	Auth       *utils.Auth
	ActivityDB *model.ActivityModel
	RewardDB   *model.RewardGrantModel
	GiftPackDB *model.GiftPackModel
	// ActivityPlayer is the GP-303 returning-user source: account x game
	// activity records (reported by courier-adapter after session issue). The
	// table is always created; it stays empty when no upstream is wired
	// (returning-user activities never match, fail-closed).
	ActivityPlayer *model.PlayerActivityModel
	Notify         *notify.Client
	// AnalyticsSvc is the GP-402 analytics fact delivery port (data-panel
	// /internal/events); a no-op when DATA_PANEL_URL is unset.
	AnalyticsSvc analytics.Client
	// AnalyticsRelay is the GP-402 outbox redelivery loop; nil = DATA_PANEL_URL
	// unset (no-op, no scanning).
	AnalyticsRelay *analytics.Relay
	// AnalyticsOutbox is the GP-402 fact event outbox (table always created; no rows written while disabled).
	AnalyticsOutbox *model.AnalyticsOutboxModel
	// NotifyRelay is the GP-306 business notification outbox redelivery loop;
	// nil = COMMUNITY_URL unset (no-op, no scanning).
	NotifyRelay *notify.Relay
	// NotifyOutbox is the GP-306 business notification outbox (table always created; no rows written while disabled).
	NotifyOutbox *model.NotifyOutboxModel
}

func NewServiceContext(c config.Config) *ServiceContext {
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err)
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Error("WARN: JWT_SECRET uses the built-in demo value; production must override it via the environment variable")
	}

	db, err := model.Open(c.MySQL.DataSource)
	if err != nil {
		panic(fmt.Sprintf("open db: %v", err))
	}
	activityDB := model.NewActivityModel(db)
	if err := activityDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create activity tables: %v", err))
	}
	rewardDB := model.NewRewardGrantModel(db)
	if err := rewardDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create reward grant tables: %v", err))
	}
	giftPackDB := model.NewGiftPackModel(db)
	if err := giftPackDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create gift pack tables: %v", err))
	}
	// GP-303 returning-user source (table always created: the returning-user
	// mechanism does not depend on deployment wiring; no record means no match)
	playerActivityDB := model.NewPlayerActivityModel(db)
	if err := playerActivityDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create player activity tables: %v", err))
	}
	// GP-402 analytics fact delivery (DATA_PANEL_URL unset = no-op): failures
	// land in the outbox first (idempotent persistence) and the Relay redelivers
	// periodically; the outbox table is always created (no migration needed when
	// the data panel is deployed later), and no rows are written while disabled.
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
	// GP-306 business notification compensation (COMMUNITY_URL unset = no-op):
	// failures land in the outbox first (idempotent persistence) and the Relay
	// redelivers periodically; the outbox table is always created (no migration
	// needed when community is deployed later), and no rows are written while
	// disabled. Redelivery safety is guaranteed by community-side
	// UNIQUE(user,actor,type,target) deduplication.
	notifyOutbox := model.NewNotifyOutboxModel(db)
	if err := notifyOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create notify outbox tables: %v", err))
	}
	notifyClient := notify.New(c.Notify.CommunityUrl, c.Notify.CatalogUrl, c.Notify.Token, notifyOutbox)
	notifyRelay := notify.NewRelay(notifyOutbox, notifyClient,
		time.Second*time.Duration(c.Notify.OutboxIntervalSeconds),
		int(c.Notify.OutboxMaxAttempts),
		time.Hour*time.Duration(c.Notify.OutboxRetentionHours))

	return &ServiceContext{
		Config:          c,
		Auth:            utils.NewAuth(c.Auth.JWTSecret),
		ActivityDB:      activityDB,
		RewardDB:        rewardDB,
		GiftPackDB:      giftPackDB,
		ActivityPlayer:  playerActivityDB,
		Notify:          notifyClient,
		AnalyticsSvc:    analyticsClient,
		AnalyticsRelay:  analyticsRelay,
		AnalyticsOutbox: analyticsOutbox,
		NotifyRelay:     notifyRelay,
		NotifyOutbox:    notifyOutbox,
	}
}
