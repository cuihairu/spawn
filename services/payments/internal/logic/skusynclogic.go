package logic

// GP-202 deployment-side SKU registration: payment_products (server-side
// pricing facts) are registered/re-priced into the teller price table via the
// Courier admin surface v1.2 POST /v1/payments/admin/skus (idempotent overwrite
// = re-pricing; existing orders are unaffected). An explicit admin action
// rather than a product-creation hook — price table alignment is pushed by
// operations after configuring products, so the product creation flow never
// touches the network implicitly. When the admin surface is unwired
// (AdminToken not configured) it fails closed with 503 and never fakes
// registration success; the scope is resolved through the GP-002 mapping and a
// spawn game id is never passed through as a Courier scope; the registration
// payload carries the same scope value (contract v1.3 SKU isolation: a SKU is
// only visible and purchasable within its own game scope).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/payments/courier"
	"github.com/tappi/tappi/services/payments/internal/courierscope"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type SkuSyncLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSkuSyncLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SkuSyncLogic {
	return &SkuSyncLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// SyncGame registers every product of a game (including disabled ones — the
// price table is a pricing fact, while the purchasable gate remains this
// side's enabled flag) one by one into the teller price table; partial
// failures are recorded per item and the rest continue, and the result
// includes synced/failed counts for operations to review and re-push.
func (l *SkuSyncLogic) SyncGame(req *types.GamePathRequest, authHeader string) (*types.SkuSyncResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	adminToken := l.svcCtx.Config.Courier.AdminToken
	if adminToken == "" {
		return nil, newAPIError(http.StatusServiceUnavailable, "Courier admin surface not wired (admin credentials not configured)")
	}
	gameID, env, err := l.resolveCourierScope(req.GameId)
	if err != nil {
		return nil, err
	}
	products, err := l.svcCtx.ProductDB.ListByGame(req.GameId, false)
	if err != nil {
		l.Errorf("list products for sku sync failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query products")
	}
	items := make([]types.SkuSyncItem, 0, len(products))
	synced, failed := 0, 0
	for _, p := range products {
		_, err := l.svcCtx.Courier.AdminSku(gameID, env, adminToken, &courier.AdminSkuReq{
			SkuId:       p.Id,
			ProductId:   p.ProductId,
			Form:        p.Form,
			AmountCents: p.AmountCents,
			Currency:    p.Currency,
			// Contract v1.3 SKU scope isolation: registration carries the
			// scope, so the SKU is only visible and purchasable within its own
			// game scope (old gateways ignore unknown fields, registration
			// stays global).
			GameID: gameID,
			Env:    env,
		})
		item := types.SkuSyncItem{SkuId: p.Id, Synced: err == nil}
		if err != nil {
			item.Error = skuSyncErrorText(err)
			l.Errorf("sku sync %s failed: %v", p.Id, err)
			failed++
		} else {
			synced++
		}
		items = append(items, item)
	}
	detail, _ := json.Marshal(map[string]any{
		"game_id": req.GameId, "synced": synced, "failed": failed,
	})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "courier_sku_sync", Detail: string(detail), Ip: ip,
	})
	return &types.SkuSyncResponse{
		GameId: req.GameId, Items: items,
		Synced: int64(synced), Failed: int64(failed),
	}, nil
}

// resolveCourierScope spawn game id → Courier scope (GP-002 mapping is the
// authority; same scope as order/callback/admin surfaces).
func (l *SkuSyncLogic) resolveCourierScope(spawnGameID string) (string, string, error) {
	scope, err := l.svcCtx.ScopeRes.Resolve(spawnGameID)
	if err != nil {
		if errors.Is(err, courierscope.ErrMappingNotFound) {
			return "", "", newAPIError(http.StatusBadGateway, "this game is not connected to Courier payment (no mapping)")
		}
		l.Errorf("resolve courier scope for game %s failed: %v", spawnGameID, err)
		return "", "", newAPIError(http.StatusBadGateway, "failed to resolve payment wiring")
	}
	return scope.CourierGameId, scope.Env, nil
}

// skuSyncErrorText per-item result error text: Courier contract error codes
// are recorded verbatim (operations can act on the code); everything else is
// generalized without leaking internal details.
func skuSyncErrorText(err error) string {
	var ae *courier.APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return "SYNC_FAILED"
}
