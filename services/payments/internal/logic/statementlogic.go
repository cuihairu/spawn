package logic

// GP-205 vendor statements: aggregate paid amounts / discount coverage /
// refund deductions from the read-only projection, compute the contract split
// base and difference; manual confirmation + CSV export, confirm first and
// never pay out automatically (F23).
//
// The source of truth remains the Courier teller (design §3.1); this service
// only aggregates factual copies. There is no global order/settlement HTTP API
// (boundary 6), so statements are snapshotted by merchant dimension by this
// service. Discount coverage is wired (GP-305 coupon discount ledger
// coupon_order_links ⋈ order_projection, 1dab81a); refund deductions count
// only EXECUTED refunds (the executor is wired 6176ea1; before the Courier
// refund endpoint deployment is activated, refunds stay PENDING and the
// deduction is 0).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/payments/internal/notify"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// StatementLogic vendor statement admin surface.
type StatementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewStatementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *StatementLogic {
	return &StatementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Generate generates a statement snapshot (regenerating the same key updates
// the draft; confirmed returns 409).
func (l *StatementLogic) Generate(req *types.GenerateStatementRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	vendor := strings.TrimSpace(req.Vendor)
	if vendor == "" {
		return nil, newAPIError(http.StatusBadRequest, "vendor cannot be empty")
	}
	if req.PartnerId <= 0 {
		return nil, newAPIError(http.StatusBadRequest, "merchant ownership must be a positive integer")
	}
	if req.SplitRateBp < 0 || req.SplitRateBp > 10000 {
		return nil, newAPIError(http.StatusBadRequest, "split rate basis points must be within 0~10000")
	}
	start, end := strings.TrimSpace(req.PeriodStart), strings.TrimSpace(req.PeriodEnd)
	if start == "" || end == "" || start > end {
		return nil, newAPIError(http.StatusBadRequest, "invalid period")
	}
	existing, err := l.svcCtx.StatementDB.GetByKey(vendor, req.PartnerId, start, end)
	if err != nil && !errors.Is(err, model.ErrStatementNotFound) {
		l.Errorf("get statement key failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	if existing != nil && existing.Status == model.StatementStatusConfirmed {
		return nil, newAPIError(http.StatusConflict, "statement for this period is already confirmed, cannot regenerate")
	}
	if existing != nil && existing.Status == model.StatementStatusDisputed {
		return nil, newAPIError(http.StatusConflict, "statement for this period has an unresolved dispute, review it first")
	}

	paid, err := l.svcCtx.StatementDB.StatementPaidAggregate(req.PartnerId, start, end)
	if err != nil {
		l.Errorf("paid aggregate failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to aggregate paid amounts")
	}
	refund, err := l.svcCtx.StatementDB.StatementRefundAggregate(req.PartnerId, start, end)
	if err != nil {
		l.Errorf("refund aggregate failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to aggregate refund deductions")
	}
	// Discount coverage (GP-305 coupon discount: coupon_order_links aggregated by paid order)
	discount, err := l.svcCtx.StatementDB.StatementDiscountAggregate(req.PartnerId, start, end)
	if err != nil {
		l.Errorf("discount aggregate failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to aggregate discount coverage")
	}
	base := paid.Amount - discount - refund
	split := base * req.SplitRateBp / 10000
	settlement := int64(0)
	if existing != nil {
		settlement = existing.Settlement // regeneration keeps the manually entered settlement
	}
	st := &model.VendorStatement{
		Vendor: vendor, PartnerId: req.PartnerId, PeriodStart: start, PeriodEnd: end,
		PaidTotal: paid.Amount, DiscountTotal: discount, RefundTotal: refund,
		SplitBase: base, SplitRateBp: req.SplitRateBp, SplitAmount: split,
		Settlement: settlement, Diff: base - settlement, OrderCount: paid.Count,
		Status: model.StatementStatusDraft, CreatedBy: userID,
	}
	if err := l.svcCtx.StatementDB.UpsertStatement(st); err != nil {
		l.Errorf("upsert statement failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to save statement")
	}
	got, err := l.svcCtx.StatementDB.GetByKey(vendor, req.PartnerId, start, end)
	if err != nil {
		l.Errorf("reload statement failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to read statement")
	}
	detail, _ := json.Marshal(map[string]any{
		"vendor": vendor, "partner_id": req.PartnerId, "period": start + "~" + end,
		"paid": paid.Amount, "discount": discount, "refund": refund, "split_base": base,
		"split_rate_bp": req.SplitRateBp, "split_amount": split,
	})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_generate", Detail: string(detail), Ip: ip,
	})
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// List statement list (filterable by vendor/partner/status).
func (l *StatementLogic) List(req *types.StatementListRequest, authHeader string) (*types.StatementListResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.StatementDB.ListStatements(req.Vendor, req.PartnerId, req.Status, 50, 0)
	if err != nil {
		l.Errorf("list statements failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statements")
	}
	detail, _ := json.Marshal(map[string]string{"vendor": req.Vendor, "status": req.Status})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_list", Detail: string(detail), Ip: ip,
	})
	items := make([]types.StatementView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toStatementView(r))
	}
	return &types.StatementListResponse{Items: items}, nil
}

// Get statement detail.
func (l *StatementLogic) Get(req *types.StatementPathRequest, authHeader string) (*types.StatementResponse, error) {
	_, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	return &types.StatementResponse{Statement: toStatementView(st)}, nil
}

// UpdateSettlement manually enters the channel settlement amount and
// recomputes the difference (unchangeable after confirmation).
func (l *StatementLogic) UpdateSettlement(req *types.UpdateSettlementRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if req.Settlement < 0 {
		return nil, newAPIError(http.StatusBadRequest, "settlement amount cannot be negative")
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	if st.Status == model.StatementStatusConfirmed {
		return nil, newAPIError(http.StatusConflict, "statement already confirmed, settlement cannot be changed")
	}
	if err := l.svcCtx.StatementDB.UpdateSettlement(req.Id, req.Settlement, st.SplitBase-req.Settlement); err != nil {
		l.Errorf("update settlement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update settlement")
	}
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "settlement": req.Settlement, "diff": st.SplitBase - req.Settlement})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_settlement", Detail: string(detail), Ip: ip,
	})
	got, _ := l.svcCtx.StatementDB.Get(req.Id)
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// Confirm manual confirmation (confirm first, payout is never automatic).
func (l *StatementLogic) Confirm(req *types.StatementPathRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	if st.Status == model.StatementStatusConfirmed {
		return nil, newAPIError(http.StatusConflict, "statement already confirmed")
	}
	if err := l.svcCtx.StatementDB.ConfirmStatement(req.Id, userID); err != nil {
		l.Errorf("confirm statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to confirm statement")
	}
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "split_amount": st.SplitAmount, "diff": st.Diff})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_confirm", Detail: string(detail), Ip: ip,
	})
	got, _ := l.svcCtx.StatementDB.Get(req.Id)
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// ResolveDispute operations review resolution of a dispute (GP-404): clears
// the dispute flag and returns the document to draft, so operations can edit
// the settlement and then confirm. Dispute details (dispute_by/reason) are
// recorded in the audit log.
func (l *StatementLogic) ResolveDispute(req *types.StatementPathRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	if st.Status != model.StatementStatusDisputed {
		return nil, newAPIError(http.StatusConflict, "statement has no pending dispute")
	}
	if err := l.svcCtx.StatementDB.ClearDispute(req.Id); err != nil {
		l.Errorf("resolve dispute %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to resolve dispute")
	}
	// GP-404 versioned dispute record: close the latest open dispute round
	// (fill in reviewer/time). No open round (disputes filed on legacy documents
	// before record-keeping went live) is not treated as failure.
	if ok, err := l.svcCtx.StatementDB.ResolveLatestDisputeRound(req.Id, userID); err != nil {
		l.Errorf("resolve dispute round statement %d failed: %v", req.Id, err)
	} else if !ok {
		l.Infof("resolve dispute statement %d: no open dispute round", req.Id)
	}
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "dispute_by": st.DisputeBy, "reason": st.DisputeReason, "diff": st.Diff})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_dispute_resolved", Detail: string(detail), Ip: ip,
	})
	// GP-404 dispute review result flows back to the partner (in-app message):
	// tell the dispute filer the review conclusion, so they can return to the
	// console and confirm again. Fire-and-forget (the notify contract returns no
	// error); no-op when community is not deployed; does not affect the review
	// result.
	if st.DisputeBy > 0 {
		l.svcCtx.NotifySvc.Publish(notify.Notification{
			UserIds: []int64{st.DisputeBy}, Type: "statement_dispute_resolved", TargetId: req.Id,
			Content: "您的对账单异议已复核，可前往合作方后台重新确认", // i18n-keep
		})
	}
	got, _ := l.svcCtx.StatementDB.Get(req.Id)
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// DisputeRounds dispute round timeline (GP-404 versioned records): returns all
// dispute rounds (including unresolved ones) in ascending round order, for
// operations to trace difference responsibility during review. Operations/admin
// roles only.
func (l *StatementLogic) DisputeRounds(req *types.StatementPathRequest, authHeader string) (*types.StatementDisputeRoundsResponse, error) {
	if _, err := requireAdmin(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	rounds, err := l.svcCtx.StatementDB.ListDisputeRounds(st.Id)
	if err != nil {
		l.Errorf("list dispute rounds %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query dispute rounds")
	}
	items := make([]types.StatementDisputeRoundView, 0, len(rounds))
	for _, r := range rounds {
		items = append(items, types.StatementDisputeRoundView{
			Id: r.Id, StatementId: r.StatementId, Round: r.RoundNo,
			DisputeBy: r.DisputeBy, DisputeAt: r.DisputeAt,
			DisputeReason: r.DisputeReason, DiffAtDispute: r.DiffAtDispute,
			ResolvedBy: r.ResolvedBy, ResolvedAt: r.ResolvedAt,
		})
	}
	return &types.StatementDisputeRoundsResponse{
		StatementId: st.Id, Status: st.Status, Items: items,
	}, nil
}

// Export exports the statement as CSV (line items + summary); returns the file name and content.
func (l *StatementLogic) Export(req *types.StatementPathRequest, authHeader string) (string, []byte, error) {
	userID, ip := actorFrom(l.ctx)
	role, err := requireAdmin(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return "", nil, err
	}
	st, err := l.svcCtx.StatementDB.Get(req.Id)
	if errors.Is(err, model.ErrStatementNotFound) {
		return "", nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("get statement %d failed: %v", req.Id, err)
		return "", nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	items, err := l.svcCtx.StatementDB.StatementLineItems(st.PartnerId, st.PeriodStart, st.PeriodEnd)
	if err != nil {
		l.Errorf("line items %d failed: %v", req.Id, err)
		return "", nil, newAPIError(http.StatusInternalServerError, "failed to read line items")
	}
	var b strings.Builder
	b.WriteString("order_id,game_id,account_id,sku_id,status,amount_cents,paid_at\n")
	for _, it := range items {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%s,%d,%s\n", it.OrderId, it.GameId, it.AccountId, it.SkuId, it.Status, it.AmountCents, it.PaidAt)
	}
	fmt.Fprintf(&b, "summary,paid_total=%d,discount_total=%d,refund_total=%d,split_base=%d,split_amount=%d,settlement=%d,diff=%d,order_count=%d\n",
		st.PaidTotal, st.DiscountTotal, st.RefundTotal, st.SplitBase, st.SplitAmount, st.Settlement, st.Diff, st.OrderCount)
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "rows": len(items)})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: role, Action: "statement_export", Detail: string(detail), Ip: ip,
	})
	filename := fmt.Sprintf("statement-%d-%d.csv", st.PartnerId, st.Id)
	return filename, []byte(b.String()), nil
}

func toStatementView(s *model.VendorStatement) types.StatementView {
	return types.StatementView{
		Id: s.Id, Vendor: s.Vendor, PartnerId: s.PartnerId, PeriodStart: s.PeriodStart, PeriodEnd: s.PeriodEnd,
		PaidTotal: s.PaidTotal, DiscountTotal: s.DiscountTotal, RefundTotal: s.RefundTotal,
		SplitBase: s.SplitBase, SplitRateBp: s.SplitRateBp, SplitAmount: s.SplitAmount,
		Settlement: s.Settlement, Diff: s.Diff, OrderCount: s.OrderCount, Status: s.Status,
		ConfirmedBy: s.ConfirmedBy, ConfirmedAt: s.ConfirmedAt,
		DisputeBy: s.DisputeBy, DisputeAt: s.DisputeAt, DisputeReason: s.DisputeReason,
		CreatedBy: s.CreatedBy,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}
