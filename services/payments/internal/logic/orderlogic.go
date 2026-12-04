package logic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/payments/courier"
	"github.com/tappi/tappi/services/payments/internal/courierscope"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// OrderLogic order access: the source of truth lives in Courier (teller); this
// service does not replicate the state machine and only forwards order creation
// plus amount/currency/merchant ownership verification and the callback
// signature verification seam.
//
// Auth red line (integration design §1): do not assume JWT interop — the
// platform token carries no scope and cannot serve as a Courier game session.
// When forwarding player order creation/order queries to Courier, the Bearer
// must be the Courier session token the client carries (X-Courier-Authorization,
// obtained via GP-201 on-behalf login/exchange), and the platform JWT is never
// passed through; a missing token fails closed with 401, never silently
// falling back to the platform JWT.
type OrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrderLogic {
	return &OrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func envOr(env string) string {
	if strings.TrimSpace(env) == "" {
		return "prod"
	}
	return env
}

// courierError maps Courier contract errors to semantic status codes.
func courierError(err error) error {
	var apiErr *courier.APIError
	if e, ok := err.(*courier.APIError); ok {
		apiErr = e
	}
	switch {
	case apiErr == nil:
		return newAPIError(http.StatusBadGateway, "payment service temporarily unavailable")
	case apiErr.IsCode("PAYMENT_SKU_NOT_FOUND"):
		return newAPIError(http.StatusNotFound, "product not found or not purchasable")
	case apiErr.IsCode("PAYMENT_ORDER_NOT_FOUND"):
		return newAPIError(http.StatusNotFound, "order not found")
	case apiErr.IsCode("PAYMENT_RISK_REJECTED"):
		return newAPIError(http.StatusForbidden, "rejected by risk control")
	case apiErr.IsCode("PAYMENT_INVALID_SIGNATURE"):
		return newAPIError(http.StatusForbidden, "invalid callback signature")
	case apiErr.IsCode("PAYMENT_ORDER_STATE"):
		return newAPIError(http.StatusConflict, "order state does not allow this operation")
	default:
		return newAPIError(http.StatusBadGateway, "payment service error: "+apiErr.Message)
	}
}

// requireCourierSession validates the Courier session token the client carries
// (X-Courier-Authorization, extracted by the handler layer). A missing token
// fails closed with 401: never silently falls back to the platform JWT
// (integration design §1 red line).
func requireCourierSession(courierAuth string) error {
	if strings.TrimSpace(courierAuth) == "" {
		return newAPIError(http.StatusUnauthorized,
			"missing Courier session token, enter the game first to obtain a session (X-Courier-Authorization)")
	}
	return nil
}

// resolveCourierScope resolves the spawn game id into the scope header values
// for Courier calls (X-Courier-Game-Id / X-Courier-Env = courier_game_id + env,
// GP-002 mapping) and returns the capability bits (login/payment/download/
// support, consumed as the caller's fail-closed gate). The Courier token the
// client obtains via GP-201 is bound to the courier-side scope; passing through
// the spawn game id always yields 502 "token scope mismatch" (verified in live
// walkthrough). Resolution failure fails closed, never silently falling back to
// passing through the spawn id.
func (l *OrderLogic) resolveCourierScope(spawnGameID string) (*courierscope.Scope, error) {
	scope, err := l.svcCtx.ScopeRes.Resolve(spawnGameID)
	if err != nil {
		if errors.Is(err, courierscope.ErrMappingNotFound) {
			return nil, newAPIError(http.StatusBadGateway, "this game is not wired to Courier payment (no mapping)")
		}
		l.Errorf("resolve courier scope for game %s failed: %v", spawnGameID, err)
		return nil, newAPIError(http.StatusBadGateway, "failed to resolve payment wiring")
	}
	return scope, nil
}

// CreateOrder player order creation: scope=path gameId. First verify product
// ownership (the product must belong to this game and be enabled — cross-game
// access gets 404 without leaking existence), then forward the order to
// Courier, and finally verify that the returned order's amount/currency match
// the server-side configuration (guards against config drift/client quotes).
// GP-203: when a recharge target is present, verify the game server's
// ownership and open state, and record the order→server/role/product
// association in the delivery ledger (delivery facts, not the order state
// machine).
func (l *OrderLogic) CreateOrder(req *types.CreateOrderRequest, bearer string) (*types.OrderResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := requireCourierSession(bearer); err != nil {
		return nil, err
	}
	product, err := l.svcCtx.ProductDB.Get(req.SkuId)
	if err == model.ErrProductNotFound {
		return nil, newAPIError(http.StatusNotFound, "product not found")
	}
	if err != nil {
		l.Errorf("get product failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query product")
	}
	if !product.Enabled || product.GameId != req.GameId {
		return nil, newAPIError(http.StatusNotFound, "product not found or not purchasable")
	}
	// Recharge target verification: the game server must belong to this game
	// and be open (GP-201 server catalog is authoritative)
	if req.ServerId > 0 {
		open, err := catalogServerOpen(l.ctx, l.svcCtx, product.GameId, req.ServerId)
		if err != nil {
			l.Errorf("check server %d of game %s failed: %v", req.ServerId, product.GameId, err)
			return nil, newAPIError(http.StatusBadGateway, "game server service unavailable")
		}
		if !open {
			return nil, newAPIError(http.StatusNotFound, "game server not found or not open")
		}
	}
	// Scope follows the mapping (the client token is bound to the courier-side
	// scope); req.Env does not participate in the scope header, clients cannot
	// pick a scope (GP-002 mapping is authoritative).
	scope, err := l.resolveCourierScope(product.GameId)
	if err != nil {
		return nil, err
	}
	// GP-002 capability gate: payment not enabled for the game (payment
	// capability defaults to false, fail-closed) → reject the order with 403
	// instead of faking success. Same policy as the login/support capability
	// gates (sessionlogic/supportlogic 403). Queries/callbacks set no gate —
	// existing orders are unaffected by capability retirement.
	if !scope.Payment {
		return nil, newAPIError(http.StatusForbidden, "payment is not enabled for this game")
	}
	order, err := l.svcCtx.Courier.CreateOrder(scope.CourierGameId, scope.Env, bearer, req.SkuId)
	if err != nil {
		return nil, courierError(err)
	}
	// Amount/currency verification: server-side configuration wins; a Courier
	// mismatch → reject (drift guard)
	if order.AmountCents != product.AmountCents || order.Currency != product.Currency {
		l.Errorf("order amount/currency mismatch: sku=%s configured=%d%s courier=%d%s",
			req.SkuId, product.AmountCents, product.Currency, order.AmountCents, order.Currency)
		return nil, newAPIError(http.StatusConflict, "order amount does not match product configuration")
	}
	// GP-305 coupon quote: the client only submits coupon_ids; amount/threshold/
	// stacking are all computed server-side. Roll back locked coupons on lock
	// failure (coupon taken concurrently); the order stays unpaid CREATED on the
	// Courier side (orphans can be dropped) and the player can simply retry; the
	// discount is not forwarded to Courier (Frozen is read-only, see todo).
	discountCents, applied, err := NewCouponLogic(l.ctx, l.svcCtx).ApplyCoupons(
		order.Id, product.GameId, req.SkuId, userID, product.AmountCents, req.CouponIds)
	if err != nil {
		return nil, err
	}
	// Delivery ledger: order → recharge target/product snapshot (delivery
	// facts; the teller Deliver hook's webhook surface uses it to locate the
	// game server). A recording failure rejects the order — an order without a
	// target will inevitably stall, so prefer a player retry over creating a
	// stuck order.
	target := &model.DeliveryOrder{
		OrderId:     order.Id,
		GameId:      product.GameId,
		ServerId:    req.ServerId,
		RoleId:      req.RoleId,
		AccountId:   fmt.Sprintf("%d", userID),
		SkuId:       req.SkuId,
		ProductId:   product.ProductId,
		Form:        product.Form,
		AmountCents: product.AmountCents,
		Currency:    product.Currency,
	}
	if err := l.svcCtx.DeliveryDB.CreateTarget(target); err != nil && !errors.Is(err, model.ErrDeliveryOrderExists) {
		l.Errorf("record delivery target failed: order=%s err=%v", order.Id, err)
		// P0 fix: on late order-creation failure roll back locked coupons (a
		// no-coupon order is a no-op); release failure is only logged without
		// masking the original error, leftover locks are cleaned up by the
		// timeout release scan.
		l.releaseOrderCoupons(order.Id, req.CouponIds)
		return nil, newAPIError(http.StatusInternalServerError, "failed to record delivery target, please retry")
	}
	// Order read-only projection (fact copy): a CREATED snapshot; status is
	// reported later by the callback (PAID) and the delivery surface
	// (DELIVERED); this service does not advance the state machine.
	// DiscountCents is the coupon-funded share (GP-305, used to offset the
	// GP-205 revenue-share base).
	if err := l.svcCtx.ProjectionDB.UpsertFromOrder(&model.OrderProjection{
		OrderId: order.Id, GameId: product.GameId, PartnerId: product.PartnerId,
		AccountId: fmt.Sprintf("%d", userID), BaseQuantity: product.BaseQuantity,
		SkuId: req.SkuId, ProductId: product.ProductId, Form: product.Form,
		AmountCents: product.AmountCents, DiscountCents: discountCents,
		Currency: product.Currency, Status: order.Status,
	}); err != nil {
		l.Errorf("project order failed: order=%s err=%v", order.Id, err)
		// P0 fix: same policy as CreateTarget failure — roll back locked
		// coupons, then reject.
		l.releaseOrderCoupons(order.Id, req.CouponIds)
		return nil, newAPIError(http.StatusInternalServerError, "failed to project order, please retry")
	}
	resp := &types.OrderResponse{Order: toTypesOrder(order)}
	if discountCents > 0 {
		resp.DiscountCents = discountCents
		resp.PayAmountCents = product.AmountCents - discountCents
		resp.Coupons = applied
	}
	return resp, nil
}

// releaseOrderCoupons rolls back locked coupons when order creation fails:
// releases coupons locked to orderID back to claimed (P0 fix). Locks can only
// exist when coupon_ids were given (no-coupon orders are a no-op); release
// failure is only logged without masking the original error, leftover locks
// are cleaned up by the timeout release scan.
func (l *OrderLogic) releaseOrderCoupons(orderID string, couponIDs []int64) {
	if len(couponIDs) == 0 {
		return
	}
	if err := l.svcCtx.CouponDB.ReturnCouponsByOrder(orderID); err != nil {
		l.Errorf("release locked coupons for failed order=%s err=%v", orderID, err)
	}
}

// GetOrder player order query (scope=mapped courier scope; Courier ownership
// check: not the owner → 404).
func (l *OrderLogic) GetOrder(req *types.OrderQueryRequest, bearer string) (*types.OrderResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := requireCourierSession(bearer); err != nil {
		return nil, err
	}
	scope, err := l.resolveCourierScope(req.GameId)
	if err != nil {
		return nil, err
	}
	order, err := l.svcCtx.Courier.GetOrder(scope.CourierGameId, scope.Env, bearer, req.OrderId)
	if err != nil {
		return nil, courierError(err)
	}
	return &types.OrderResponse{Order: toTypesOrder(order)}, nil
}

// ListMyOrders the player's own orders (Courier read-only projection, updatedAt
// descending).
func (l *OrderLogic) ListMyOrders(gameID, env, bearer string) (*types.OrderListResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := requireCourierSession(bearer); err != nil {
		return nil, err
	}
	scope, err := l.resolveCourierScope(gameID)
	if err != nil {
		return nil, err
	}
	orders, err := l.svcCtx.Courier.ListOrders(scope.CourierGameId, scope.Env, bearer)
	if err != nil {
		return nil, courierError(err)
	}
	items := make([]types.Order, 0, len(orders))
	for _, o := range orders {
		items = append(items, toTypesOrder(&o))
	}
	return &types.OrderListResponse{Items: items, NextCursor: ""}, nil
}

// ListSkus purchasable SKU list for the player (scope=path gameId, enabled
// products only).
func (l *OrderLogic) ListSkus(gameID string) (*types.ProductListResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	products, err := l.svcCtx.ProductDB.ListByGame(gameID, true)
	if err != nil {
		l.Errorf("list enabled products failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query product")
	}
	items := make([]types.Product, 0, len(products))
	for _, p := range products {
		items = append(items, *toTypesProduct(p))
	}
	return &types.ProductListResponse{Items: items}, nil
}

func toTypesOrder(o *courier.Order) types.Order {
	return types.Order{
		Id: o.Id, Status: o.Status, SkuId: o.SkuId, ProductId: o.ProductId,
		Form: o.Form, AmountCents: o.AmountCents, Currency: o.Currency,
		PayToken: o.PayToken, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
		PaidAt: o.PaidAt, DeliveredAt: o.DeliveredAt,
	}
}
