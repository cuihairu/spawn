package logic

// GP-404 partner self-service statement confirmation and settlement difference
// handling (F12/F23):
// a partner (partner role + the partner_id bound in game-catalog) can only
// see/operate on statements under their own name
// (vendor_statements.partner_id equality) — row-level isolation; documents not
// belonging to the caller always return 404 (preventing cross-partner
// enumeration).
//
// Permission isolation is accepted with the feature: the role authority lives
// in game-catalog /me (requirePartnerRole); this service does not copy role
// data. Export uses the same partner scope.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// PartnerStatementLogic partner self-service statement surface.
type PartnerStatementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPartnerStatementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PartnerStatementLogic {
	return &PartnerStatementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// List statements under the caller's own name (filterable by vendor/status;
// excludes other partners' documents).
func (l *PartnerStatementLogic) List(req *types.PartnerStatementListRequest, authHeader string) (*types.StatementListResponse, error) {
	userID, ip := actorFrom(l.ctx)
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.StatementDB.ListStatements(strings.TrimSpace(req.Vendor), partnerID, strings.TrimSpace(req.Status), 50, 0)
	if err != nil {
		l.Errorf("partner list statements failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statements")
	}
	detail, _ := json.Marshal(map[string]any{"partner_id": partnerID, "vendor": req.Vendor, "status": req.Status})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: "partner", Action: "partner_statement_list", Detail: string(detail), Ip: ip,
	})
	items := make([]types.StatementView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toStatementView(r))
	}
	return &types.StatementListResponse{Items: items}, nil
}

// Get statement detail under the caller's own name (ids belonging to other partners always return 404).
func (l *PartnerStatementLogic) Get(req *types.StatementPathRequest, authHeader string) (*types.StatementResponse, error) {
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("partner get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	return &types.StatementResponse{Statement: toStatementView(st)}, nil
}

// Export exports the caller's own statement as CSV (line items + summary), same scope as Get.
func (l *PartnerStatementLogic) Export(req *types.StatementPathRequest, authHeader string) (string, []byte, error) {
	userID, ip := actorFrom(l.ctx)
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return "", nil, err
	}
	st, err := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	if errors.Is(err, model.ErrStatementNotFound) {
		return "", nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("partner get statement %d failed: %v", req.Id, err)
		return "", nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	items, err := l.svcCtx.StatementDB.StatementLineItems(st.PartnerId, st.PeriodStart, st.PeriodEnd)
	if err != nil {
		l.Errorf("partner line items %d failed: %v", req.Id, err)
		return "", nil, newAPIError(http.StatusInternalServerError, "failed to read line items")
	}
	var b strings.Builder
	b.WriteString("order_id,game_id,account_id,sku_id,status,amount_cents,paid_at\n")
	for _, it := range items {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%s,%d,%s\n", it.OrderId, it.GameId, it.AccountId, it.SkuId, it.Status, it.AmountCents, it.PaidAt)
	}
	fmt.Fprintf(&b, "summary,paid_total=%d,discount_total=%d,refund_total=%d,split_base=%d,split_amount=%d,settlement=%d,diff=%d,order_count=%d\n",
		st.PaidTotal, st.DiscountTotal, st.RefundTotal, st.SplitBase, st.SplitAmount, st.Settlement, st.Diff, st.OrderCount)
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "partner_id": partnerID, "rows": len(items)})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: "partner", Action: "partner_statement_export", Detail: string(detail), Ip: ip,
	})
	filename := fmt.Sprintf("partner-statement-%d-%d.csv", st.PartnerId, st.Id)
	return filename, []byte(b.String()), nil
}

// Confirm partner statement confirmation (F23: confirm first, payout is never
// automatic). Only drafts can be confirmed; disputed documents must be
// reviewed by operations before confirmation — a partner cannot self-certify
// a dispute as valid.
func (l *PartnerStatementLogic) Confirm(req *types.StatementPathRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	st, err := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("partner get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	switch st.Status {
	case model.StatementStatusConfirmed:
		return nil, newAPIError(http.StatusConflict, "statement already confirmed")
	case model.StatementStatusDisputed:
		return nil, newAPIError(http.StatusConflict, "statement has an unresolved dispute, contact operations for review")
	}
	if err := l.svcCtx.StatementDB.ConfirmStatement(req.Id, userID); err != nil {
		l.Errorf("partner confirm statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to confirm statement")
	}
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "partner_id": partnerID, "split_amount": st.SplitAmount, "diff": st.Diff})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: "partner", Action: "partner_statement_confirm", Detail: string(detail), Ip: ip,
	})
	got, _ := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// Dispute partner files a dispute over settlement differences (GP-404
// difference handling): only allowed when a difference exists (diff ≠ 0), a
// reason is required for the record; after the dispute the document moves to
// disputed and requires operations review.
func (l *PartnerStatementLogic) Dispute(req *types.DisputeStatementRequest, authHeader string) (*types.StatementResponse, error) {
	userID, ip := actorFrom(l.ctx)
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if len(reason) < 2 {
		return nil, newAPIError(http.StatusBadRequest, "dispute reason cannot be empty")
	}
	if len(reason) > 256 {
		return nil, newAPIError(http.StatusBadRequest, "dispute reason too long")
	}
	st, err := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	if errors.Is(err, model.ErrStatementNotFound) {
		return nil, newAPIError(http.StatusNotFound, "statement not found")
	}
	if err != nil {
		l.Errorf("partner get statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query statement")
	}
	if st.Status == model.StatementStatusConfirmed {
		return nil, newAPIError(http.StatusConflict, "statement already confirmed, no further disputes allowed")
	}
	if st.Diff == 0 {
		return nil, newAPIError(http.StatusConflict, "no settlement difference in this period, no dispute needed")
	}
	if err := l.svcCtx.StatementDB.DisputeStatement(req.Id, userID, reason); err != nil {
		l.Errorf("partner dispute statement %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to file dispute")
	}
	// GP-404 versioned dispute records: one row per dispute round (including a
	// snapshot of the difference at that time), the main table keeps only the
	// latest round; record failure does not block the main dispute flow (the
	// timeline can be reconstructed from audit later).
	round, err := l.svcCtx.StatementDB.RecordDisputeRound(req.Id, userID, reason, st.Diff)
	if err != nil {
		l.Errorf("record dispute round statement %d failed: %v", req.Id, err)
	}
	detail, _ := json.Marshal(map[string]any{"id": req.Id, "partner_id": partnerID, "diff": st.Diff, "reason": reason, "round": round})
	_ = l.svcCtx.ProjectionDB.LogAudit(&model.OrderAuditLog{
		ActorId: userID, ActorRole: "partner", Action: "partner_statement_dispute", Detail: string(detail), Ip: ip,
	})
	got, _ := l.svcCtx.StatementDB.GetForPartner(req.Id, partnerID)
	return &types.StatementResponse{Statement: toStatementView(got)}, nil
}

// Differences settlement difference list (the caller's own documents with
// diff ≠ 0, ordered by absolute difference descending) — the partner-side
// self-check entry point, sourced from the same data with the same scope as
// the operations-side Get/List.
func (l *PartnerStatementLogic) Differences(req *types.StatementListRequest, authHeader string) (*types.StatementListResponse, error) {
	partnerID, err := requirePartnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.StatementDB.ListDifferences(partnerID, strings.TrimSpace(req.Vendor), 50)
	if err != nil {
		l.Errorf("partner list differences failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query settlement differences")
	}
	items := make([]types.StatementView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toStatementView(r))
	}
	return &types.StatementListResponse{Items: items}, nil
}
