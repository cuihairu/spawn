package svc

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tappi/tappi/services/payments/courier"
	"github.com/tappi/tappi/services/payments/internal/analytics"
	"github.com/tappi/tappi/services/payments/internal/channel"
	"github.com/tappi/tappi/services/payments/internal/config"
	"github.com/tappi/tappi/services/payments/internal/courierscope"
	"github.com/tappi/tappi/services/payments/internal/delivery"
	"github.com/tappi/tappi/services/payments/internal/notify"
	"github.com/tappi/tappi/services/payments/internal/promotion"
	"github.com/tappi/tappi/services/payments/internal/refundexec"
	"github.com/tappi/tappi/services/payments/model"
	"github.com/tappi/tappi/services/payments/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type ServiceContext struct {
	Config       config.Config
	Auth         *utils.Auth
	ProductDB    *model.ProductModel
	DeliveryDB   *model.DeliveryModel
	ProjectionDB *model.OrderProjectionModel
	StatementDB  *model.StatementModel
	EvalDB       *model.PromotionEvalModel
	CouponDB     *model.CouponModel
	Courier      *courier.Client
	// ScopeRes GP-202 integration gap: spawn_game_id → courier scope resolution
	// client (courier-adapter /internal/games/:id/mapping, X-Internal-Token).
	ScopeRes *courierscope.Client
	Sandbox  *channel.SandboxHMAC
	// Real real-channel adapter registry (selects the native signature
	// verification adapter by channel name, GP-202).
	Real            *channel.RealAdapter
	Dispatcher      *delivery.Dispatcher
	PromotionBridge *promotion.Bridge
	AnalyticsSvc    analytics.Client
	AnalyticsRelay  *analytics.Relay // nil = DATA_PANEL_URL not configured (no-op, not started)
	AnalyticsOutbox *model.AnalyticsOutboxModel
	NotifySvc       notify.Client
	// NotifyRelay GP-404 business notification outbox redelivery loop; nil =
	// COMMUNITY_URL not configured (no-op, scan not started).
	NotifyRelay *notify.Relay
	// NotifyOutbox GP-404 business notification outbox (table always created,
	// no rows written when disabled).
	NotifyOutbox *model.NotifyOutboxModel
	// RefundExec GP-204 refund executor (PENDING → Courier admin refund endpoint
	// → EXECUTED/REJECTED); nil = COURIER_PAYMENTS_ADMIN_TOKEN not configured
	// (no-op, refunds stay PENDING, never fakes success).
	RefundExec *refundexec.Executor
}

func NewServiceContext(c config.Config) *ServiceContext {
	// Production secret guard: empty secret panics, built-in demo values warn
	// loudly (F28 production onboarding requirement)
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err)
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Error("WARN: JWT_SECRET uses the built-in demo value; production must override it with the JWT_SECRET environment variable")
	}
	if c.Channel.SandboxSecret == "" {
		c.Channel.SandboxSecret = utils.WellKnownSandboxSecret
	}
	if c.Channel.SandboxSecret == utils.WellKnownSandboxSecret {
		logx.Error("WARN: sandbox channel HMAC uses the built-in demo secret; restricted to development/sandbox only")
	}
	if c.Delivery.Secret == "" {
		// fail-closed: do not inject a demo value, all delivery dispatch
		// returns 403 (production must configure it explicitly)
		logx.Error("WARN: PAYMENTS_DELIVERY_SECRET not configured; delivery dispatch is fail-closed (all 403s)")
	}

	db, err := model.Open(c.MySQL.DataSource)
	if err != nil {
		panic(fmt.Sprintf("open db: %v", err))
	}
	productDB := model.NewProductModel(db)
	if err := productDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create tables: %v", err))
	}
	deliveryDB := model.NewDeliveryModel(db)
	if err := deliveryDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create delivery tables: %v", err))
	}
	projectionDB := model.NewOrderProjectionModel(db)
	if err := projectionDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create order projection tables: %v", err))
	}
	statementDB := model.NewStatementModel(db)
	if err := statementDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create statement tables: %v", err))
	}
	evalDB := model.NewPromotionEvalModel(db)
	if err := evalDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create promotion eval tables: %v", err))
	}
	couponDB := model.NewCouponModel(db)
	if err := couponDB.CreateTables(); err != nil {
		panic(fmt.Sprintf("create coupon tables: %v", err))
	}
	// GP-302 promotion evaluation bridge (PROMOTIONS_URL not configured = not
	// queued, not dispatched)
	bridge := promotion.NewBridge(evalDB, c.Promotions.BaseURL, c.Promotions.Secret,
		c.Promotions.Timeout)
	// GP-402 analytics fact delivery (DATA_PANEL_URL not configured = no-op):
	// failures land in the outbox first (idempotent persistence), and the Relay
	// retries on a schedule; the outbox table is always created (no migration
	// needed when the data panel is wired in later), and no rows are written
	// when disabled.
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
	// GP-404 dispute review results flow back to partners (COMMUNITY_URL not
	// configured = no-op): failures land in the outbox first (idempotent
	// persistence) and the Relay retries on a schedule; the outbox table is
	// always created (no migration needed when community is wired in later),
	// and no rows are written when disabled. Redelivery safety is guaranteed
	// by the community-side UNIQUE(user,actor,type,target) deduplication.
	notifyOutbox := model.NewNotifyOutboxModel(db)
	if err := notifyOutbox.CreateTables(); err != nil {
		panic(fmt.Sprintf("create notify outbox tables: %v", err))
	}
	notifyClient := notify.NewClient(c.Notify.BaseURL, c.Notify.Token, c.Notify.Timeout, notifyOutbox)
	notifyRelay := notify.NewRelay(notifyOutbox, notifyClient,
		time.Second*time.Duration(c.Notify.OutboxIntervalSeconds),
		int(c.Notify.OutboxMaxAttempts),
		time.Hour*time.Duration(c.Notify.OutboxRetentionHours))

	timeout := time.Millisecond * time.Duration(c.Courier.Timeout)
	courierClient := courier.NewClient(c.Courier.BaseURL, timeout)
	// GP-202 integration gap: spawn_game_id → courier scope resolution
	// (courier-adapter internal endpoint); unset BaseURL = order surface
	// fail-closed (no silent fallback to the spawn id).
	scopeClient := courierscope.NewClient(c.CourierAdapter.BaseURL, c.Internal.Token,
		time.Millisecond*time.Duration(c.CourierAdapter.Timeout))
	// GP-202 signature material loading: PEMs contain newlines; injection via
	// compose/orchestration-plane env vars truncates at the first newline—a
	// file: prefix is supported to read from a mounted file (same as docker
	// secrets).
	c.Channel.WechatPlatformCert = loadChannelMaterial(c.Channel.WechatPlatformCert)
	c.Channel.AlipayPublicKey = loadChannelMaterial(c.Channel.AlipayPublicKey)
	// Dispatch success → order projection DELIVERED (read-only fact copy; state
	// values come from the delivery side)
	dispatcher := delivery.NewDispatcher(deliveryDB, productDB, c.Delivery.TimeoutMs,
		time.Second*time.Duration(c.Delivery.RetryIntervalSeconds),
		func(orderID string) { _ = projectionDB.MarkDelivered(orderID, time.Now().UTC().Format(time.RFC3339)) })
	// GP-204 refund executor (PENDING → Courier admin refund endpoint; empty
	// AdminToken = nil no-op, refunds stay PENDING and never fake success).
	refundExec := refundexec.NewExecutor(projectionDB, courierClient, scopeClient, couponDB,
		c.Courier.AdminToken, time.Second*time.Duration(c.Courier.RefundExecIntervalSeconds))

	return &ServiceContext{
		Config:       c,
		Auth:         utils.NewAuth(c.Auth.JWTSecret),
		ProductDB:    productDB,
		DeliveryDB:   deliveryDB,
		ProjectionDB: projectionDB,
		StatementDB:  statementDB,
		EvalDB:       evalDB,
		CouponDB:     couponDB,
		Courier:      courierClient,
		ScopeRes:     scopeClient,
		Sandbox:      &channel.SandboxHMAC{Secret: []byte(c.Channel.SandboxSecret)},
		// Real real-channel adapter registry (GP-202): channels with injected
		// signature material can verify natively; unconfigured/unknown channels
		// fall back to a 501 placeholder (RealChannel).
		Real: channel.NewRealAdapter(channel.RealConfig{
			WechatPlatformCert: c.Channel.WechatPlatformCert,
			AlipayPublicKey:    c.Channel.AlipayPublicKey,
		}),
		Dispatcher:      dispatcher,
		PromotionBridge: bridge,
		AnalyticsSvc:    analyticsClient,
		AnalyticsRelay:  analyticsRelay,
		AnalyticsOutbox: analyticsOutbox,
		NotifySvc:       notifyClient,
		NotifyRelay:     notifyRelay,
		NotifyOutbox:    notifyOutbox,
		RefundExec:      refundExec,
	}
}

// loadChannelMaterial loads channel signature material: the `file:<path>`
// prefix reads PEM from a mounted file (same as docker secrets); other values
// are treated as PEM content verbatim, and an empty string is returned as-is
// (channel not onboarded). A file: target that cannot be read panics—the
// material was configured but loading failed, which is a deployment error;
// fail loud rather than silently degrading to "channel not onboarded".
func loadChannelMaterial(v string) string {
	if !strings.HasPrefix(v, "file:") {
		return v
	}
	path := strings.TrimPrefix(v, "file:")
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(fmt.Sprintf("load channel material from %s: %v", path, err))
	}
	return string(raw)
}
