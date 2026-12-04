package logic

// GP-204 operations order management surface: read-only projection queries +
// audit + refund/correction management adapter.
//
// The projection is a factual copy of orders (integration design §3.1); status
// comes from Courier reports and this service does not maintain a second state
// machine advancing on its own. Courier has no global order HTTP admin API
// (research §4 boundary 6), so operations search/audit go through this
// projection; the contract is not bypassed.
//
// Refund/correction: management adapter seam — register a PENDING intent +
// refund executor synchronous first run + status mapping (PENDING → executor
// → EXECUTED/REJECTED). The executor records the deduction fact via the
// Courier admin refund endpoint (payment v1.2
// /v1/payments/admin/orders/{id}/refund); transient failures stay PENDING for
// the background scan to retry, while deterministic rejections (order not
// found / unpaid / amount over paid) are set to REJECTED. When unwired
// (AdminToken not configured) the executor is nil, keeping PENDING and never
// faking success.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/payments/courier"
	"github.com/tappi/tappi/services/payments/internal/analytics"
	"github.com/tappi/tappi/services/payments/internal/courierscope"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// AdminOrderLogic operations order management surface.
type AdminOrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminOrderLogic {
	return &AdminOrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func actorFrom(ctx context.Context) (userID int64, ip string) {
	if v, ok := ctx.Value("user_id").(int64); ok {
		userID = v
	}
	if v, ok := ctx.Value("client_ip").(string); ok {
		ip = v
	}
	return userID, ip
}

// ListOrders operations order search (factual projection copy); query actions are audited.
func (l *AdminOrderLogic) ListOrders(req *types.AdminOrderQueryRequest, authHeader string) (*types.AdminOrderListResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.ProjectionDB.ListByQuery(req.GameId, req.Status, req.AccountId, int(req.Limit), int(req.Offset))
	if err != nil {
		l.Errorf("list orders failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query orders")
	}
	filter, _ := json.Marshal(map[string]string{
		"game_id": req.GameId, "status": req.Status, "account_id": req.AccountId,
	})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "order_query", Detail: string(filter), Ip: ip,
	})
	items := make([]types.OrderProjectionView, 0, len(rows))
	for _, row := range rows {
		items = append(items, toProjectionView(row))
	}
	return &types.AdminOrderListResponse{Items: items}, nil
}

// GetOrder operations order detail (factual projection copy).
func (l *AdminOrderLogic) GetOrder(req *types.OrderPathRequest, authHeader string) (*types.OrderProjectionView, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.ProjectionDB.Get(req.OrderId)
	if errors.Is(err, model.ErrOrderProjectionNotFound) {
		return nil, newAPIError(http.StatusNotFound, "order not found")
	}
	if err != nil {
		l.Errorf("get order %s failed: %v", req.OrderId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query order")
	}
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		OrderId: req.OrderId, ActorId: userID, ActorRole: role, Action: "order_view", Ip: ip,
	})
	view := toProjectionView(row)
	return &view, nil
}

// CreateRefund registers a refund/correction intent (management adapter seam) + the refund executor synchronous first run.
func (l *AdminOrderLogic) CreateRefund(req *types.CreateRefundRequest, authHeader string) (*types.RefundResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	action := strings.ToUpper(strings.TrimSpace(req.Action))
	if action == "" {
		action = model.RefundActionRefund
	}
	if action != model.RefundActionRefund && action != model.RefundActionCorrect {
		return nil, newAPIError(http.StatusBadRequest, "refund action supports REFUND/CORRECTION only")
	}
	row, err := l.svcCtx.ProjectionDB.Get(req.OrderId)
	if errors.Is(err, model.ErrOrderProjectionNotFound) {
		return nil, newAPIError(http.StatusNotFound, "order not found")
	}
	if err != nil {
		l.Errorf("get order %s for refund failed: %v", req.OrderId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query order")
	}
	if row.Status != "PAID" && row.Status != "DELIVERED" && row.Status != "CLOSED" {
		return nil, newAPIError(http.StatusConflict, "order not paid, cannot refund")
	}
	amount := req.AmountCents
	if amount <= 0 {
		amount = row.AmountCents
	}
	if amount > row.AmountCents {
		return nil, newAPIError(http.StatusBadRequest, "refund amount cannot exceed the amount paid")
	}
	refund := &model.RefundRequest{
		OrderId: req.OrderId, Action: action, AmountCents: amount,
		Reason: req.Reason, Status: model.RefundStatusPending,
		Note: "登记后由退款执行器经 Courier 管理面执行", CreatedBy: userID, // i18n-keep
	}
	if err := l.svcCtx.ProjectionDB.CreateRefund(refund); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "Duplicate") {
			return nil, newAPIError(http.StatusConflict, "this refund action is already registered for the order")
		}
		l.Errorf("create refund %s failed: %v", req.OrderId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to register refund")
	}
	detail, _ := json.Marshal(map[string]any{
		"action": action, "amount_cents": amount, "reason": req.Reason,
	})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		OrderId: req.OrderId, ActorId: userID, ActorRole: role, Action: "refund_request", Detail: string(detail), Ip: ip,
	})
	// GP-402/F24: refund request fact event (scope = request fact, not
	// execution result; the EXECUTED-scope event is emitted later once the
	// executor marks it EXECUTED)
	l.emitRefundRequested(row, action, amount)
	// Refund executor synchronous first run (PENDING → Courier admin refund
	// endpoint → EXECUTED/REJECTED); transient failures stay PENDING for the
	// background scan to retry. When the executor is nil (AdminToken not
	// configured) ExecuteOne returns pending and never fakes success.
	execution := l.svcCtx.RefundExec.ExecuteOne(req.OrderId, action)
	got, _ := l.svcCtx.ProjectionDB.GetRefund(req.OrderId, action)
	return &types.RefundResponse{Refund: toRefundView(got), Execution: execution}, nil
}

// emitRefundRequested emits the refund_requested fact event. event_id is
// derived from order id + action (matching the CreateRefund UNIQUE(order,action)
// idempotency scope); the amount is the registered amount (partial refunds use
// the registered value, not the original order amount). Fire-and-forget.
func (l *AdminOrderLogic) emitRefundRequested(row *model.OrderProjection, action string, amount int64) {
	if !l.svcCtx.AnalyticsSvc.Enabled() {
		return
	}
	l.svcCtx.AnalyticsSvc.Emit(analytics.Event{
		EventId:     "refund_requested:" + row.OrderId + ":" + action,
		EventType:   analytics.EventRefundRequested,
		UserId:      analytics.UserIDOf(row.AccountId),
		GameId:      row.GameId,
		PartnerId:   row.PartnerId,
		OrderId:     row.OrderId,
		AmountCents: amount,
		Currency:    row.Currency,
		OccurredAt:  time.Now().UTC().Format(time.RFC3339),
	})
}

// ListRefunds refund/correction intent list (filterable by status).
func (l *AdminOrderLogic) ListRefunds(req *types.RefundListRequest, authHeader string) (*types.RefundListResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.ProjectionDB.ListRefunds(req.Status, 100)
	if err != nil {
		l.Errorf("list refunds failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query refunds")
	}
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "refund_list", Detail: `{"status":"` + req.Status + `"}`, Ip: ip,
	})
	items := make([]types.RefundView, 0, len(rows))
	for _, row := range rows {
		items = append(items, toRefundView(row))
	}
	return &types.RefundListResponse{Items: items}, nil
}

// ListAudit audit log list (filterable by orderId).
func (l *AdminOrderLogic) ListAudit(req *types.AuditListRequest, authHeader string) (*types.AuditListResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.ProjectionDB.ListAudit(req.OrderId, 100)
	if err != nil {
		l.Errorf("list audit failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query audit logs")
	}
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "audit_list", Detail: `{"order_id":"` + req.OrderId + `"}`, Ip: ip,
	})
	items := make([]types.AuditView, 0, len(rows))
	for _, row := range rows {
		items = append(items, toAuditView(row))
	}
	return &types.AuditListResponse{Items: items}, nil
}

// resolveCourierScope spawn game id → Courier scope (GP-002 mapping is the
// authority; never pass a spawn game id through as a Courier scope; same scope
// as OrderLogic/CallbackLogic).
func (l *AdminOrderLogic) resolveCourierScope(spawnGameID string) (string, string, error) {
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

// CourierRedeliver broken-order reconciliation redelivery management adapter
// (payment v1.2 /v1/payments/admin/orders/{id}/redeliver, synchronous):
// orders stuck at PAID on the courier side (paid but not delivered, delivery
// webhook broken) get their Deliver hook redelivered via the admin surface —
// idempotent; already DELIVERED/CLOSED is authoritatively rejected by courier
// with 409, no second delivery (this side makes no extra status pre-check,
// since the projection may lag behind courier facts). When the admin surface
// is unwired (AdminToken not configured) it fails closed with 503 and never
// fakes redelivery success.
func (l *AdminOrderLogic) CourierRedeliver(req *types.OrderPathRequest, authHeader string) (*types.CourierRedeliverResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := l.adminRole(authHeader)
	if err != nil {
		return nil, err
	}
	adminToken := l.svcCtx.Config.Courier.AdminToken
	if adminToken == "" {
		return nil, newAPIError(http.StatusServiceUnavailable, "Courier admin surface not wired (admin credentials not configured)")
	}
	row, err := l.svcCtx.ProjectionDB.Get(req.OrderId)
	if errors.Is(err, model.ErrOrderProjectionNotFound) {
		return nil, newAPIError(http.StatusNotFound, "order not found")
	}
	if err != nil {
		l.Errorf("get order %s for redeliver failed: %v", req.OrderId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query order")
	}
	// scope is resolved from the game the order belongs to (the projection is
	// a factual copy; never treat a spawn game id as a Courier scope)
	gameID, env, err := l.resolveCourierScope(row.GameId)
	if err != nil {
		return nil, err
	}
	res, err := l.svcCtx.Courier.AdminRedeliver(gameID, env, adminToken, req.OrderId)
	if err != nil {
		return nil, mapRedeliverError(err)
	}
	detail, _ := json.Marshal(map[string]any{
		"redelivered": res.Redelivered, "courier_status": res.Order.Status,
	})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		OrderId: req.OrderId, ActorId: userID, ActorRole: role, Action: "courier_redeliver", Detail: string(detail), Ip: ip,
	})
	return &types.CourierRedeliverResponse{
		Redelivered: res.Redelivered, CourierStatus: res.Order.Status,
	}, nil
}

// mapRedeliverError maps Courier admin redelivery errors to HTTP statuses:
// deterministic rejections (not pending delivery / order not found) map to
// the corresponding business statuses, invalid/unwired admin credentials map
// to 503, everything else maps to 502 without leaking internal details.
func mapRedeliverError(err error) error {
	var ae *courier.APIError
	if !errors.As(err, &ae) {
		return newAPIError(http.StatusBadGateway, "Courier admin API call failed")
	}
	switch ae.Code {
	case "PAYMENT_ORDER_STATE":
		return newAPIError(http.StatusConflict, "order is not in pending-delivery state, cannot redeliver")
	case "PAYMENT_ORDER_NOT_FOUND":
		return newAPIError(http.StatusNotFound, "order not found on Courier side")
	case "COMMON_UNAUTHENTICATED":
		return newAPIError(http.StatusServiceUnavailable, "Courier admin credentials invalid/unwired")
	}
	return newAPIError(http.StatusBadGateway, "Courier admin API call failed")
}

// adminRole admin surface role guard (platform_admin/operator), returns the role for audit.
func (l *AdminOrderLogic) adminRole(authHeader string) (string, error) {
	return requireAdmin(l.ctx, l.svcCtx, authHeader)
}

// requireAdmin admin surface role guard (platform_admin/operator), returns the
// role for audit. game-catalog /me authoritatively decides the role; client
// claims are not trusted.
func requireAdmin(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (string, error) {
	role, _, err := platformRole(ctx, svcCtx, authHeader)
	if err != nil {
		return "", newAPIError(http.StatusBadGateway, "role service unavailable")
	}
	if role != "platform_admin" && role != "operator" {
		return "", newAPIError(http.StatusForbidden, "no permission to perform this action")
	}
	return role, nil
}

func toProjectionView(p *model.OrderProjection) types.OrderProjectionView {
	return types.OrderProjectionView{
		OrderId: p.OrderId, GameId: p.GameId, PartnerId: p.PartnerId, AccountId: p.AccountId, SkuId: p.SkuId,
		ProductId: p.ProductId, Form: p.Form, AmountCents: p.AmountCents, BaseQuantity: p.BaseQuantity,
		Currency: p.Currency,
		Status:   p.Status, PaidAt: p.PaidAt, DeliveredAt: p.DeliveredAt,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func toRefundView(r *model.RefundRequest) types.RefundView {
	return types.RefundView{
		Id: r.Id, OrderId: r.OrderId, Action: r.Action, AmountCents: r.AmountCents,
		Reason: r.Reason, Status: r.Status, Note: r.Note, CreatedBy: r.CreatedBy,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func toAuditView(a *model.OrderAuditLog) types.AuditView {
	return types.AuditView{
		Id: a.Id, OrderId: a.OrderId, ActorId: a.ActorId, ActorRole: a.ActorRole,
		Action: a.Action, Detail: a.Detail, Ip: a.Ip, CreatedAt: a.CreatedAt,
	}
}
