package config

import "github.com/zeromicro/go-zero/rest"

type Config struct {
	rest.RestConf

	// Database config (DSN containing file:/.db uses SQLite, otherwise MySQL; same probe as game-catalog)
	MySQL struct {
		DataSource string `json:",env=DATASOURCE"`
	}

	// Platform JWT verification secret (shared with user-service)
	Auth struct {
		JWTSecret string `json:",env=JWT_SECRET"`
	}

	// Courier payment gateway (contract Frozen payment v1.1, read-only do-not-fork)
	Courier struct {
		BaseURL string `json:",default=http://localhost:8080,env=COURIER_GATEWAY_URL"`
		Timeout int64  `json:",default=5000,env=COURIER_TIMEOUT"`
		// AdminToken admin-plane S2S credential (Courier payment v1.2 /v1/payments/admin/*,
		// Authorization: Bearer <token>, same value as the gateway COURIER_PAYMENTS_ADMIN_TOKEN).
		// Empty = admin-plane operations fail-closed (SKU registration / refund
		// execution / order replay go through this credential; an unconfigured value is
		// never silently skipped — refunds stay PENDING for the executor's next pass,
		// SKU registration failure errors out).
		AdminToken string `json:",env=COURIER_PAYMENTS_ADMIN_TOKEN,optional"`
		// RefundExecIntervalSeconds refund-executor scan interval (PENDING intent →
		// Courier refund endpoint → EXECUTED/REJECTED).
		RefundExecIntervalSeconds int64 `json:",default=60,env=PAYMENTS_REFUND_EXEC_INTERVAL_SECONDS"`
	}

	// GameCatalog role authority (/me): admin-plane operations such as product
	// config are authorized by platform role
	GameCatalog struct {
		BaseURL string `json:",default=http://localhost:8890,env=GAMECATALOG_BASE_URL"`
		Timeout int64  `json:",default=5000,env=GAMECATALOG_TIMEOUT"`
	}

	// CourierAdapter spawn→courier scope resolution source (GP-202 integration gap):
	// before order placement / query, fetch courier_game_id+env via the
	// courier-adapter internal endpoint (the scope the token is bound to),
	// never treat a spawn game id as a Courier scope. BaseURL unset = always fails
	// (order plane fail-closed, no silent fallback to pass-through spawn id);
	// X-Internal-Token carries the same value as courier-adapter's INTERNAL_TOKEN.
	CourierAdapter struct {
		BaseURL string `json:",env=COURIER_ADAPTER_URL,optional"`
		Timeout int64  `json:",default=3000,env=COURIER_ADAPTER_TIMEOUT"`
	}

	// Channel channel adaptation: Sandbox is for development / sandbox only
	// (HMAC-SHA256 callbacks); real channels must implement ChannelAdapter and
	// have their secrets injected via environment variables — sandbox HMAC must
	// never impersonate payment-provider signature verification (payment.md
	// v1.1 security boundary 2).
	Channel struct {
		SandboxSecret string `json:",env=PAYMENTS_SANDBOX_SECRET"`
		// GP-202 native verification material for real channels (**public** material
		// issued by the channel, no merchant private key): WeChat v3 platform
		// certificate (CERTIFICATE carrier), Alipay public key (PUBLIC KEY carrier).
		// Either empty = channel not onboarded; verification always fails with 501
		// (never falls back to sandbox HMAC).
		WechatPlatformCert string `json:",env=PAYMENTS_WECHAT_PLATFORM_CERT,optional"`
		AlipayPublicKey    string `json:",env=PAYMENTS_ALIPAY_PUBLIC_KEY,optional"`
		// CourierSecret channel relay secret (real-channel relay leg, GP-202): a
		// real-channel callback that passes native verification is relayed to the
		// Courier teller with HMAC-SHA256(this secret, body), the same value as
		// the gateway COURIER_PAYMENTS_CHANNEL_SECRET. Empty = real-channel relay
		// fail-closed 503 (never relayed with the sandbox secret); the sandbox
		// channel relay leg still uses SandboxSecret (same value assembled for the
		// sandbox teller, existing sandbox path untouched).
		CourierSecret string `json:",env=COURIER_PAYMENTS_CHANNEL_SECRET,optional"`
	}

	// Delivery delivery seam (GP-203): the production form of the teller's
	// in-process Deliver hook is a signed webhook. Secret unset = dispatch
	// fail-closed with 403 on everything (same semantics as an empty teller
	// ChannelSecret); production must inject it.
	Delivery struct {
		Secret               string `json:",env=PAYMENTS_DELIVERY_SECRET"`
		RetryIntervalSeconds int64  `json:",default=60,env=PAYMENTS_DELIVERY_RETRY_SECONDS"`
		TimeoutMs            int64  `json:",default=5000,env=PAYMENTS_DELIVERY_TIMEOUT"`
	}

	// Promotions promotion / campaign service (GP-302): after an order is PAID,
	// push the order fact for multiplier bonus evaluation. BaseURL unset = no
	// enqueue and no dispatch (behavior unchanged when the deployment does not
	// include the promotions service); Secret shares the value of promotions'
	// PROMOTIONS_REWARD_SECRET.
	Promotions struct {
		BaseURL  string `json:",env=PROMOTIONS_URL,optional"`
		Secret   string `json:",env=PROMOTIONS_REWARD_SECRET,optional"`
		Timeout  int64  `json:",default=5000,env=PROMOTIONS_TIMEOUT"`
		Interval int64  `json:",default=60,env=PROMOTIONS_EVAL_INTERVAL_SECONDS"`
	}

	// Coupon coupon domain (GP-305): coupon lock TTL and the timeout release scan
	// interval. Locks placed after order creation that stay unpaid for too long
	// (locked_at older than now-TTL) are returned to claimed by the release scan,
	// so a coupon never sticks permanently; release is an idempotent conditional
	// UPDATE, so a process restart recovering state does not double-release.
	Coupon struct {
		LockTtlSeconds         int64 `json:",default=3600,env=PAYMENTS_COUPON_LOCK_TTL_SECONDS"`
		ReleaseIntervalSeconds int64 `json:",default=300,env=PAYMENTS_COUPON_RELEASE_INTERVAL_SECONDS"`
	}

	// Analytics data-panel business analytics (GP-402/F24): delivery of PAID /
	// refund-request fact events (data-panel /internal/events, X-Internal-Token
	// carrying the same value as data-panel's INTERNAL_TOKEN). When the
	// synchronous first delivery fails the event is written to the local outbox
	// and re-delivered by the scheduled Relay (data-panel ingestion is idempotent
	// per event_id). BaseURL unset = no-op, behavior unchanged when the
	// deployment does not include the data panel.
	Analytics struct {
		BaseURL               string `json:",env=DATA_PANEL_URL,optional"`
		Token                 string `json:",env=DATA_PANEL_INTERNAL_TOKEN,optional"`
		Timeout               int64  `json:",default=3000,env=DATA_PANEL_TIMEOUT"`
		OutboxIntervalSeconds int64  `json:",default=30,env=DATA_PANEL_OUTBOX_INTERVAL_SECONDS"`
		OutboxMaxAttempts     int64  `json:",default=10,env=DATA_PANEL_OUTBOX_MAX_ATTEMPTS"`
		OutboxRetentionHours  int64  `json:",default=168,env=DATA_PANEL_OUTBOX_RETENTION_HOURS"`
	}

	// Internal S2S order-fact query guard (GP-307 after-sales ticket orderId
	// ownership strong check): GET /internal/orders/:orderId lets courier-adapter
	// verify that an order belongs to the current user / game. Token empty =
	// always 403 (fail-closed); S2S only, not routed through the gateway proxy.
	Internal struct {
		Token string `json:",env=INTERNAL_TOKEN,optional"`
	}

	// Notify in-app notification (GP-404: settlement discrepancy objection review
	// results flowing back to the partner): community /internal/notifications,
	// X-Internal-Token carrying the same value as community's INTERNAL_TOKEN.
	// BaseURL unset = no-op (zero behavior when community is not deployed).
	Notify struct {
		BaseURL string `json:",env=COMMUNITY_URL,optional"`
		Token   string `json:",env=COMMUNITY_INTERNAL_TOKEN,optional"`
		Timeout int64  `json:",default=3000,env=COMMUNITY_TIMEOUT"`
		// OutboxIntervalSeconds redelivery scan interval (default 30s).
		OutboxIntervalSeconds int64 `json:",default=30,env=COMMUNITY_NOTIFY_OUTBOX_INTERVAL_SECONDS"`
		// OutboxMaxAttempts retry cap (default 10; beyond it the row is marked
		// dropped and left on record).
		OutboxMaxAttempts int64 `json:",default=10,env=COMMUNITY_NOTIFY_OUTBOX_MAX_ATTEMPTS"`
		// OutboxRetentionHours retention window for rows already in a terminal
		// state (default 168h = 7 days).
		OutboxRetentionHours int64 `json:",default=168,env=COMMUNITY_NOTIFY_OUTBOX_RETENTION_HOURS"`
	}
}
