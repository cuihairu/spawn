package logic

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/tappi/tappi/services/payments/internal/analytics"
	"github.com/tappi/tappi/services/payments/internal/channel"
	"github.com/tappi/tappi/services/payments/internal/promotion"
	"github.com/tappi/tappi/services/payments/internal/svc"

	"github.com/zeromicro/go-zero/core/logx"
)

// CallbackLogic channel S2S callback: signature verification precedes body
// parsing (payment.md security boundary 2).
//
// Sandbox: X-Payment-Signature = HMAC-SHA256(sandboxSecret, rawBody); the
// secret is shared with the Courier teller sandbox, and after verification the
// callback is forwarded as-is (teller verifies it again).
// Real channels: the ChannelAdapter implementation performs native
// verification (platform certificate / RSA2), then builds the HMAC with the
// shared Courier channel secret for forwarding; when not connected it returns
// 501 and **never passes sandbox HMAC off as a real channel**.
type CallbackLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCallbackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CallbackLogic {
	return &CallbackLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Handle processes a channel callback; channelName selects the adapter (sandbox / real).
func (l *CallbackLogic) Handle(channelName string, rawBody []byte, signature string, meta map[string]string) error {
	var adapter channel.ChannelAdapter
	switch channelName {
	case "sandbox":
		adapter = l.svcCtx.Sandbox
	default:
		// Real channels pick the configured adapter by channel name (GP-202);
		// unconfigured/unknown channels fall back to the 501 placeholder and
		// never treat sandbox HMAC as real-channel verification.
		adapter = l.svcCtx.Real.For(channelName)
	}
	if err := adapter.VerifyNativeSignature(rawBody, signature, meta); err != nil {
		l.Errorf("channel %s verify signature failed: %v", channelName, err)
		if errors.Is(err, channel.ErrRealChannelNotConfigured) {
			return newAPIError(http.StatusNotImplemented, "real channel not connected")
		}
		return newAPIError(http.StatusForbidden, "invalid callback signature")
	}
	// Build the HMAC Courier expects (sandbox = sandbox shared secret; real
	// channels = recompute with the dedicated Courier channel secret, failing
	// closed when unconfigured and never signing on the channel's behalf)
	expected, err := l.hmacCourier(channelName, rawBody)
	if err != nil {
		l.Errorf("courier channel secret not configured for %s: %v", channelName, err)
		return newAPIError(http.StatusServiceUnavailable, "Courier channel secret not configured")
	}
	// Forward the callback to Courier: the gateway scope middleware requires
	// X-Courier-Game-Id / X-Courier-Env on every /v1/payments/* request
	// including callbacks (missing = COMMON_INVALID_ARGUMENT); callbacks carry
	// no Bearer token, so ownership can only be provided by this service after
	// resolving the mapping from the order projection (order creation already
	// validated the same mapping; the projection's game_id is the authoritative
	// ownership).
	gameID, env, err := l.resolveCourierScope(rawBody)
	if err != nil {
		l.Errorf("resolve courier scope for callback failed: %v", err)
		return newAPIError(http.StatusBadGateway, "failed to resolve payment callback ownership")
	}
	if err := l.svcCtx.Courier.ForwardCallback(rawBody, expected, gameID, env); err != nil {
		l.Errorf("forward callback to courier failed: %v", err)
		return newAPIError(http.StatusBadGateway, "failed to forward payment callback")
	}
	// Project the order as PAID (factual copy; the status value comes from
	// Courier accepting the callback, not advanced by this service)
	l.projectPaid(rawBody)
	// GP-402 business analytics: order_paid fact event (event_id derived from
	// the order id, idempotent under replay)
	l.emitOrderPaid(rawBody)
	// GP-305 coupon redemption: locked coupons linked to the order → used
	// (idempotent; no linked coupons = no-op)
	l.redeemOrderCoupons(rawBody)
	// GP-302 enqueue promotion reward evaluation (behavior unchanged when the
	// promotion service is not deployed)
	l.enqueueRewardEvaluation(rawBody, channelName)
	return nil
}

// resolveCourierScope resolves the Courier scope owning the callback order:
// orderId → order projection game_id → mapping (courier_game_id + env). If any
// of the three hops fails, the forwarding target scope cannot be determined,
// so it fails closed without forwarding — the gateway always returns 400
// without a scope, and pushing to the wrong game scope is worse than
// rejecting. Order creation already validated the mapping with the same
// resolution, so the happy path always succeeds here.
func (l *CallbackLogic) resolveCourierScope(rawBody []byte) (string, string, error) {
	if l.svcCtx.ProjectionDB == nil || l.svcCtx.ScopeRes == nil {
		return "", "", errors.New("callback ownership resolver not initialized")
	}
	orderID, _ := callbackOrderFields(rawBody)
	if orderID == "" {
		return "", "", errors.New("callback body missing orderId")
	}
	proj, err := l.svcCtx.ProjectionDB.Get(orderID)
	if err != nil {
		return "", "", fmt.Errorf("query order projection %s: %w", orderID, err)
	}
	scope, err := l.svcCtx.ScopeRes.Resolve(proj.GameId)
	if err != nil {
		return "", "", fmt.Errorf("query mapping game=%s: %w", proj.GameId, err)
	}
	return scope.CourierGameId, scope.Env, nil
}

// callbackOrderFields extracts the order id and paid time from the raw
// callback body: real-channel callback bodies differ per channel —
// sandbox/WeChat v3 use JSON ({"orderId","paidAt"}), Alipay async notifications
// use form encoding (orderId=...&paidAt=...). JSON parse failure falls back to
// form parsing (exposed by GP-202 integration testing: connected Alipay
// callbacks previously always got 502 "callback body missing orderId"); if
// neither yields a value the result is empty and the caller applies its own
// policy (fail closed or skip).
func callbackOrderFields(rawBody []byte) (orderID, paidAt string) {
	var body struct {
		OrderId string `json:"orderId"`
		PaidAt  string `json:"paidAt"`
	}
	if err := json.Unmarshal(rawBody, &body); err == nil {
		return body.OrderId, body.PaidAt
	}
	if form, err := url.ParseQuery(string(rawBody)); err == nil {
		return form.Get("orderId"), form.Get("paidAt")
	}
	return "", ""
}

// redeemOrderCoupons parses the orderId from the callback body and redeems the
// linked coupons (locked → used). Parse failures are only logged and do not
// affect the callback result (coupons stay locked to the order and can be
// recovered via refund clawback).
func (l *CallbackLogic) redeemOrderCoupons(rawBody []byte) {
	orderID, _ := callbackOrderFields(rawBody)
	if orderID == "" {
		return
	}
	if err := NewCouponLogic(l.ctx, l.svcCtx).RedeemOrderCoupons(orderID); err != nil {
		l.Errorf("redeem coupons for order=%s failed: %v", orderID, err)
	}
}

// projectPaid parses the orderId from the callback body and projects it as
// PAID (parse failures are only logged and do not affect the callback result —
// the callback has already been accepted idempotently).
func (l *CallbackLogic) projectPaid(rawBody []byte) {
	orderID, paidAt := callbackOrderFields(rawBody)
	if orderID == "" {
		l.Errorf("parse callback for projection failed: %s", rawBody)
		return
	}
	if err := l.svcCtx.ProjectionDB.MarkPaid(orderID, paidAt); err != nil {
		l.Errorf("project paid order=%s failed: %v", orderID, err)
	}
}

// emitOrderPaid GP-402/F24: emits the order_paid fact event to the data panel
// after PAID. Amount/game/account always come from the order projection
// (transactional fact), never from the callback body; event_id is derived from
// the order id ("order_paid:<orderId>"), so the data panel ignores callback
// replays via UNIQUE. Failures are only logged (fire-and-forget; when the data
// panel is not deployed Enabled=false and nothing is assembled).
func (l *CallbackLogic) emitOrderPaid(rawBody []byte) {
	if !l.svcCtx.AnalyticsSvc.Enabled() {
		return
	}
	orderID, _ := callbackOrderFields(rawBody)
	if orderID == "" {
		return
	}
	proj, err := l.svcCtx.ProjectionDB.Get(orderID)
	if err != nil {
		l.Errorf("load projection for analytics order=%s failed: %v", orderID, err)
		return
	}
	l.svcCtx.AnalyticsSvc.Emit(analytics.Event{
		EventId:     "order_paid:" + proj.OrderId,
		EventType:   analytics.EventOrderPaid,
		UserId:      analytics.UserIDOf(proj.AccountId),
		GameId:      proj.GameId,
		PartnerId:   proj.PartnerId,
		OrderId:     proj.OrderId,
		AmountCents: proj.AmountCents,
		Currency:    proj.Currency,
		OccurredAt:  proj.PaidAt,
	})
}

// enqueueRewardEvaluation GP-302: after PAID, enqueues reward evaluation based
// on projection + delivery ledger facts (base quantity is the server-fixed
// product value captured at order time). Failures are only logged (the queue
// scan retries as a fallback; the rare not-enqueued cases remain traceable via
// projection/ledger facts and do not block the callback).
func (l *CallbackLogic) enqueueRewardEvaluation(rawBody []byte, channelName string) {
	if !l.svcCtx.PromotionBridge.Enabled() {
		return
	}
	orderID, _ := callbackOrderFields(rawBody)
	if orderID == "" {
		return
	}
	proj, err := l.svcCtx.ProjectionDB.Get(orderID)
	if err != nil {
		l.Errorf("load projection for reward eval order=%s failed: %v", orderID, err)
		return
	}
	serverID, roleID := int64(0), ""
	if d, err := l.svcCtx.DeliveryDB.Get(orderID); err == nil {
		serverID, roleID = d.ServerId, d.RoleId
	}
	facts := promotion.Facts{
		OrderId:      proj.OrderId,
		GameId:       proj.GameId,
		ServerId:     serverID,
		RoleId:       roleID,
		AccountId:    proj.AccountId,
		SkuId:        proj.SkuId,
		ProductId:    proj.ProductId,
		Channel:      channelName,
		PaidCents:    proj.AmountCents,
		Currency:     proj.Currency,
		PaidAt:       proj.PaidAt,
		BaseQuantity: proj.BaseQuantity,
	}
	// GP-303 first-purchase/cumulative facts: computed from the projection
	// (first purchase = no earlier PAID/DELIVERED order for the same account in
	// the same game; cumulative net = PAID/DELIVERED paid amounts − EXECUTED
	// refunds). Projection query failure fails closed without enqueueing (no
	// wrong facts are pushed; the failure is logged for inspection).
	firstPurchase, err := l.svcCtx.ProjectionDB.HasEarlierPaidOrder(proj.AccountId, proj.GameId, proj.OrderId)
	if err != nil {
		l.Errorf("first purchase fact order=%s failed: %v", proj.OrderId, err)
		return
	}
	facts.FirstPurchase = !firstPurchase
	cumulative, err := l.svcCtx.ProjectionDB.AccountGameNetCents(proj.AccountId, proj.GameId)
	if err != nil {
		l.Errorf("cumulative fact order=%s failed: %v", proj.OrderId, err)
		return
	}
	facts.CumulativeCents = cumulative
	if err := l.svcCtx.PromotionBridge.Enqueue(orderID, channelName, facts); err != nil {
		l.Errorf("enqueue reward eval order=%s failed: %v", orderID, err)
	}
}

// errCourierSecretMissing: the Courier channel secret for the real-channel
// forwarding leg is not configured (empty). Fails closed: forwarding is
// refused rather than signed with the sandbox secret (F15 red line — the
// sandbox secret belongs only to the sandbox channel; real-channel forwarding
// must never use it to sign the HMAC).
var errCourierSecretMissing = errors.New("courier channel secret not configured")

// hmacCourier computes the channel HMAC-SHA256 forwarded to Courier: the
// sandbox channel uses the sandbox shared secret (assembled with the same
// value in the sandbox teller); real channels must use the dedicated Courier
// channel secret (same value as the gateway's
// COURIER_PAYMENTS_CHANNEL_SECRET) — unconfigured means error, and the caller
// fails closed and refuses to forward.
func (l *CallbackLogic) hmacCourier(channelName string, rawBody []byte) (string, error) {
	secret := l.svcCtx.Config.Channel.SandboxSecret
	if channelName != "sandbox" {
		secret = l.svcCtx.Config.Channel.CourierSecret
		if secret == "" {
			return "", errCourierSecretMissing
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	return hex.EncodeToString(mac.Sum(nil)), nil
}
