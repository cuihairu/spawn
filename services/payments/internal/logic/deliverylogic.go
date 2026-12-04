package logic

// GP-203 delivery seam: the signed webhook landing surface for the teller
// Deliver hook + the redelivery/recovery admin surface. Signature verification
// precedes parsing (aligned with the payment.md security boundary 2 policy);
// when the Secret is unset, dispatch fails closed (all 403) with no bypass.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/tappi/tappi/services/payments/internal/delivery"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// DeliveryLogic delivery dispatch webhook + redelivery admin surface.
type DeliveryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeliveryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeliveryLogic {
	return &DeliveryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Dispatch handles the delivery dispatch webhook (S2S, no Bearer): HMAC-SHA256
// signature verification precedes body parsing; a missing/mismatched signature
// is always 403. Delivery failure returns 502 (the caller, the teller Deliver
// hook, propagates the error so the order stays PAID and can be reconciled).
func (l *DeliveryLogic) Dispatch(rawBody []byte, signature string) error {
	secret := l.svcCtx.Config.Delivery.Secret
	if secret == "" {
		// fail-closed: an unconfigured dispatch secret rejects everything, no
		// bypass of any kind
		l.Error("delivery dispatch rejected: PAYMENTS_DELIVERY_SECRET not configured")
		return newAPIError(http.StatusForbidden, "delivery dispatch is not configured")
	}
	if signature == "" {
		return newAPIError(http.StatusForbidden, "missing delivery signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal([]byte(signature), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return newAPIError(http.StatusForbidden, "invalid delivery signature")
	}
	// Parse only after signature verification passes
	var in delivery.Instruction
	if err := json.Unmarshal(rawBody, &in); err != nil || strings.TrimSpace(in.OrderId) == "" {
		return newAPIError(http.StatusBadRequest, "invalid delivery instruction")
	}
	if err := l.svcCtx.Dispatcher.Dispatch(l.ctx, in); err != nil {
		l.Errorf("deliver order=%s failed: %v", in.OrderId, err)
		return newAPIError(http.StatusBadGateway, "delivery failed: "+err.Error())
	}
	return nil
}

// ConfigureEndpoint configures the game server delivery endpoint
// (platform_admin/operator).
func (l *DeliveryLogic) ConfigureEndpoint(req *types.SetDeliveryEndpointRequest, authHeader string) (*types.DeliveryEndpointResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(req.Endpoint)
	secret := strings.TrimSpace(req.Secret)
	if endpoint == "" || secret == "" {
		return nil, newAPIError(http.StatusBadRequest, "delivery endpoint and secret must not be empty")
	}
	if u, err := url.Parse(endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, newAPIError(http.StatusBadRequest, "delivery endpoint must be an http(s) URL")
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if err := l.svcCtx.DeliveryDB.UpsertEndpoint(&model.DeliveryEndpoint{
		GameId: req.GameId, Endpoint: endpoint, Secret: secret, Enabled: enabled,
	}); err != nil {
		l.Errorf("upsert delivery endpoint failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to save delivery endpoint")
	}
	return l.endpointView(req.GameId)
}

// GetEndpoint views the game server delivery endpoint configuration (the
// secret is only reported as set/unset).
func (l *DeliveryLogic) GetEndpoint(req *types.DeliveryEndpointPathRequest, authHeader string) (*types.DeliveryEndpointResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	return l.endpointView(req.GameId)
}

func (l *DeliveryLogic) endpointView(gameId string) (*types.DeliveryEndpointResponse, error) {
	ep, err := l.svcCtx.DeliveryDB.GetEndpoint(gameId)
	if errors.Is(err, model.ErrDeliveryEndpointNotFound) {
		return nil, newAPIError(http.StatusNotFound, "delivery endpoint not configured")
	}
	if err != nil {
		l.Errorf("get delivery endpoint failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query delivery endpoint")
	}
	return &types.DeliveryEndpointResponse{Endpoint: types.DeliveryEndpointView{
		GameId: ep.GameId, Endpoint: ep.Endpoint, SecretSet: ep.Secret != "", Enabled: ep.Enabled, UpdatedAt: ep.UpdatedAt,
	}}, nil
}

// ListDeliveries admin delivery list (filterable by game/status).
func (l *DeliveryLogic) ListDeliveries(req *types.DeliveryListRequest, authHeader string) (*types.DeliveryListResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.DeliveryDB.ListByGame(req.GameId, req.Status, 100)
	if err != nil {
		l.Errorf("list deliveries failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query delivery list")
	}
	items := make([]types.DeliveryOrderView, 0, len(rows))
	for _, row := range rows {
		items = append(items, toDeliveryView(row))
	}
	return &types.DeliveryListResponse{Items: items}, nil
}

// Redeliver redelivery entry point (platform_admin/operator): immediately
// re-dispatches an undelivered order. Already-delivered orders are rejected
// (idempotency red line: never deliver twice).
func (l *DeliveryLogic) Redeliver(req *types.DeliveryOrderPathRequest, authHeader string) error {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return err
	}
	row, err := l.svcCtx.DeliveryDB.Get(req.OrderId)
	if errors.Is(err, model.ErrDeliveryOrderNotFound) {
		return newAPIError(http.StatusNotFound, "delivery record not found")
	}
	if err != nil {
		l.Errorf("get delivery %s failed: %v", req.OrderId, err)
		return newAPIError(http.StatusInternalServerError, "failed to query delivery record")
	}
	if row.Status == model.DeliveryStatusDelivered {
		return newAPIError(http.StatusConflict, "order already delivered, will not deliver again")
	}
	return l.dispatchRow(row)
}

// BackfillTarget backfills the recharge target (for orders missing a target in
// the ledger or created after ledger backfill).
func (l *DeliveryLogic) BackfillTarget(req *types.BackfillTargetRequest, authHeader string) error {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return err
	}
	if req.ServerId <= 0 {
		return newAPIError(http.StatusBadRequest, "game server must not be empty")
	}
	row, err := l.svcCtx.DeliveryDB.Get(req.OrderId)
	if errors.Is(err, model.ErrDeliveryOrderNotFound) {
		return newAPIError(http.StatusNotFound, "delivery record not found")
	}
	if err != nil {
		l.Errorf("get delivery %s failed: %v", req.OrderId, err)
		return newAPIError(http.StatusInternalServerError, "failed to query delivery record")
	}
	if row.Status == model.DeliveryStatusDelivered {
		return newAPIError(http.StatusConflict, "order already delivered, target cannot be changed")
	}
	if err := l.svcCtx.DeliveryDB.SetTarget(req.OrderId, req.ServerId, req.RoleId); err != nil {
		l.Errorf("backfill target failed: %v", err)
		return newAPIError(http.StatusInternalServerError, "failed to backfill target")
	}
	return nil
}

func (l *DeliveryLogic) dispatchRow(row *model.DeliveryOrder) error {
	if err := l.svcCtx.Dispatcher.Dispatch(l.ctx, delivery.Instruction{
		OrderId:     row.OrderId,
		AccountId:   row.AccountId,
		SkuId:       row.SkuId,
		ProductId:   row.ProductId,
		Form:        row.Form,
		AmountCents: row.AmountCents,
		Currency:    row.Currency,
	}); err != nil {
		l.Errorf("redeliver order=%s failed: %v", row.OrderId, err)
		return newAPIError(http.StatusBadGateway, "delivery failed: "+err.Error())
	}
	return nil
}

func toDeliveryView(o *model.DeliveryOrder) types.DeliveryOrderView {
	return types.DeliveryOrderView{
		OrderId: o.OrderId, GameId: o.GameId, ServerId: o.ServerId, RoleId: o.RoleId,
		AccountId: o.AccountId, SkuId: o.SkuId, ProductId: o.ProductId, Form: o.Form,
		AmountCents: o.AmountCents, Currency: o.Currency, Status: o.Status,
		Attempts: o.Attempts, LastError: o.LastError, NextRetryAt: o.NextRetryAt,
		DeliveredAt: o.DeliveredAt, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
	}
}
