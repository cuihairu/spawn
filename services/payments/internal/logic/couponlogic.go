package logic

// GP-305 coupon logic: admin surface (coupon definition/state machine) +
// player side (claim/my coupons) + order quoting (ApplyCoupons: threshold/
// discount/stacking validation + placeholder lock + redemption link ledger).
// Amounts are always computed server-side; the client only submits sku_id +
// coupon_ids (never trusted amounts).
//
// Coupon state machine: claimed → locked (order placeholder, guards against
// concurrent double use) → used (redeemed on PAID) → claimed (returned on
// refund EXECUTED, see the MarkRefundExecuted hook).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// CouponLogic implements coupon logic.
type CouponLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCouponLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CouponLogic {
	return &CouponLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

func validateCouponConfig(cfg *types.CouponConfig) error {
	if strings.TrimSpace(cfg.Code) == "" || strings.TrimSpace(cfg.Name) == "" {
		return newAPIError(http.StatusBadRequest, "coupon code/name must not be empty")
	}
	if strings.TrimSpace(cfg.GameId) == "" {
		return newAPIError(http.StatusBadRequest, "game ownership must not be empty")
	}
	if cfg.DiscountType != model.CouponDiscountFixed && cfg.DiscountType != model.CouponDiscountPercentBp {
		return newAPIError(http.StatusBadRequest, "discount type must be fixed or percent_bp")
	}
	if cfg.DiscountValue <= 0 {
		return newAPIError(http.StatusBadRequest, "discount value must be positive")
	}
	if cfg.DiscountType == model.CouponDiscountPercentBp && cfg.DiscountValue > 10000 {
		return newAPIError(http.StatusBadRequest, "percentage discount must not exceed 100%")
	}
	if cfg.ThresholdCents < 0 {
		return newAPIError(http.StatusBadRequest, "threshold must not be negative")
	}
	if cfg.PerUserLimit <= 0 {
		return newAPIError(http.StatusBadRequest, "per_user_limit must be a positive integer")
	}
	if cfg.StartAt == "" || cfg.EndAt == "" {
		return newAPIError(http.StatusBadRequest, "start/end time must not be empty")
	}
	if cfg.StartAt > cfg.EndAt {
		return newAPIError(http.StatusBadRequest, "start time must not be later than end time")
	}
	return nil
}

func (l *CouponLogic) Create(req *types.CreateCouponRequest, authHeader string) (*types.CouponResponse, error) {
	userID, _ := actorFrom(l.ctx)
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	if err := validateCouponConfig(&req.CouponConfig); err != nil {
		return nil, err
	}
	c := &model.Coupon{
		Code: req.Code, Name: req.Name, GameId: req.GameId, SkuId: req.SkuId,
		ThresholdCents: req.ThresholdCents, DiscountType: req.DiscountType,
		DiscountValue: req.DiscountValue, Stackable: req.Stackable,
		PerUserLimit: req.PerUserLimit, TotalCount: req.TotalCount,
		StartAt: req.StartAt, EndAt: req.EndAt,
		Status: model.CouponStatusDraft, CreatedBy: userID,
	}
	if err := l.svcCtx.CouponDB.CreateCoupon(c); err != nil {
		l.Errorf("create coupon failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create coupon")
	}
	got, _ := l.svcCtx.CouponDB.GetCoupon(c.Id)
	return &types.CouponResponse{Coupon: toCouponView(got, 0)}, nil
}

func (l *CouponLogic) Update(req *types.UpdateCouponRequest, authHeader string) (*types.CouponResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	if err := validateCouponConfig(&req.CouponConfig); err != nil {
		return nil, err
	}
	existing, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	if existing.Status != model.CouponStatusDraft {
		return nil, newAPIError(http.StatusConflict, "only drafts are editable (published coupons must be disabled or revised first)")
	}
	c := &model.Coupon{
		Id: req.Id, Code: req.Code, Name: req.Name, GameId: req.GameId, SkuId: req.SkuId,
		ThresholdCents: req.ThresholdCents, DiscountType: req.DiscountType,
		DiscountValue: req.DiscountValue, Stackable: req.Stackable,
		PerUserLimit: req.PerUserLimit, TotalCount: req.TotalCount,
		StartAt: req.StartAt, EndAt: req.EndAt,
	}
	if err := l.svcCtx.CouponDB.UpdateCoupon(c); err != nil {
		l.Errorf("update coupon %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update coupon")
	}
	got, _ := l.svcCtx.CouponDB.GetCoupon(req.Id)
	return &types.CouponResponse{Coupon: toCouponView(got, 0)}, nil
}

func (l *CouponLogic) Publish(req *types.CouponPathRequest, authHeader string) (*types.CouponResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	c, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	if c.Status != model.CouponStatusDraft {
		return nil, newAPIError(http.StatusConflict, "only drafts can be published")
	}
	if err := l.svcCtx.CouponDB.SetCouponStatus(req.Id, model.CouponStatusPublished); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to publish coupon")
	}
	got, _ := l.svcCtx.CouponDB.GetCoupon(req.Id)
	used, _ := l.svcCtx.CouponDB.CountCouponUsed(req.Id)
	return &types.CouponResponse{Coupon: toCouponView(got, used)}, nil
}

func (l *CouponLogic) Disable(req *types.CouponPathRequest, authHeader string) (*types.CouponResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	c, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	if c.Status != model.CouponStatusPublished {
		return nil, newAPIError(http.StatusConflict, "only published coupons can be disabled")
	}
	if err := l.svcCtx.CouponDB.SetCouponStatus(req.Id, model.CouponStatusDisabled); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to disable coupon")
	}
	got, _ := l.svcCtx.CouponDB.GetCoupon(req.Id)
	used, _ := l.svcCtx.CouponDB.CountCouponUsed(req.Id)
	return &types.CouponResponse{Coupon: toCouponView(got, used)}, nil
}

func (l *CouponLogic) Revise(req *types.CouponPathRequest, authHeader string) (*types.CouponResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	c, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	if c.Status == model.CouponStatusDraft {
		return nil, newAPIError(http.StatusConflict, "already a draft")
	}
	if err := l.svcCtx.CouponDB.SetCouponStatus(req.Id, model.CouponStatusDraft); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to revert to draft")
	}
	got, _ := l.svcCtx.CouponDB.GetCoupon(req.Id)
	used, _ := l.svcCtx.CouponDB.CountCouponUsed(req.Id)
	return &types.CouponResponse{Coupon: toCouponView(got, used)}, nil
}

func (l *CouponLogic) List(req *types.CouponListRequest, authHeader string) (*types.CouponListResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.CouponDB.ListCoupons(req.GameId, req.Status, 100)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	items := make([]types.CouponView, 0, len(rows))
	for _, c := range rows {
		used, _ := l.svcCtx.CouponDB.CountCouponUsed(c.Id)
		items = append(items, toCouponView(c, used))
	}
	return &types.CouponListResponse{Items: items}, nil
}

func (l *CouponLogic) Get(req *types.CouponPathRequest, authHeader string) (*types.CouponResponse, error) {
	if err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	c, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	used, _ := l.svcCtx.CouponDB.CountCouponUsed(req.Id)
	return &types.CouponResponse{Coupon: toCouponView(c, used)}, nil
}

// Claim player claim (idempotent: the same request_id returns the existing
// record; per_user_limit caps claims).
func (l *CouponLogic) Claim(req *types.ClaimCouponRequest) (*types.ClaimCouponResponse, error) {
	userID, _ := actorFrom(l.ctx)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	req.RequestId = strings.TrimSpace(req.RequestId)
	if req.RequestId == "" {
		return nil, newAPIError(http.StatusBadRequest, "idempotency key request_id must not be empty")
	}
	c, err := l.svcCtx.CouponDB.GetCoupon(req.Id)
	if errors.Is(err, model.ErrCouponNotFound) {
		return nil, newAPIError(http.StatusNotFound, "coupon not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
	}
	if c.Status != model.CouponStatusPublished {
		return nil, newAPIError(http.StatusConflict, "coupon is not live or has been taken down")
	}
	if l.now() < c.StartAt || l.now() > c.EndAt {
		return nil, newAPIError(http.StatusConflict, "coupon is not within its validity period")
	}
	uc, created, err := l.svcCtx.CouponDB.ClaimCoupon(&model.UserCoupon{
		CouponId: c.Id, UserId: userID, RequestId: req.RequestId,
	})
	if err != nil {
		l.Errorf("claim coupon %d user %d failed: %v", c.Id, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to claim coupon")
	}
	// Only fresh inserts run the per-user limit check (idempotent replays
	// return the existing record without double counting)
	if created {
		if err := l.ensureClaimLimit(c, userID); err != nil {
			return nil, err
		}
	}
	return &types.ClaimCouponResponse{Coupon: toUserCouponView(uc, c)}, nil
}

func (l *CouponLogic) ensureClaimLimit(c *model.Coupon, userID int64) error {
	// Count only claimed toward the quota (P0 fix): locked is a transient order
	// placeholder state (after timeout release it returns to claimed and stays
	// constrained); locking does not add holdings, and counting it would let a
	// placeholder eat a claim slot.
	n, err := l.svcCtx.CouponDB.CountUserCouponClaimed(c.Id, userID)
	if err != nil {
		return newAPIError(http.StatusInternalServerError, "failed to query coupon eligibility")
	}
	if n > c.PerUserLimit {
		return newAPIError(http.StatusConflict, "claim limit reached")
	}
	return nil
}

// MyCoupons the player's own coupons (filterable by status).
func (l *CouponLogic) MyCoupons(status string) (*types.MyCouponsResponse, error) {
	userID, _ := actorFrom(l.ctx)
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	rows, err := l.svcCtx.CouponDB.ListUserCoupons(userID, status, 100)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query my coupons")
	}
	items := make([]types.UserCouponView, 0, len(rows))
	for _, uc := range rows {
		c, err := l.svcCtx.CouponDB.GetCoupon(uc.CouponId)
		if err != nil {
			continue
		}
		items = append(items, toUserCouponView(uc, c))
	}
	return &types.MyCouponsResponse{Items: items}, nil
}

// ApplyCoupons order quoting: validates threshold/discount/stacking/ownership/
// occupancy, locks coupons and records the redemption link ledger. Returns the
// total discount and the applied coupon list. Concurrency-safe: a conditional
// UPDATE (claimed→locked) guarantees one coupon is held by a single order; a
// partial failure rolls back the already-locked coupons. Amounts are computed
// entirely server-side.
func (l *CouponLogic) ApplyCoupons(orderID, gameID, skuID string, userID int64, listPrice int64, couponIDs []int64) (int64, []types.CouponApplied, error) {
	if len(couponIDs) == 0 {
		return 0, nil, nil
	}
	// Deduplicate, preserving order
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(couponIDs))
	for _, id := range couponIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return 0, nil, nil
	}
	now := l.now()
	type item struct {
		coupon *model.Coupon
		uc     *model.UserCoupon
		disc   int64
	}
	items := make([]item, 0, len(ids))
	total := int64(0)
	// Pre-validate (no state lock, snapshot first)
	for _, id := range ids {
		c, err := l.svcCtx.CouponDB.GetCoupon(id)
		if errors.Is(err, model.ErrCouponNotFound) {
			return 0, nil, newAPIError(http.StatusBadRequest, "coupon not found")
		}
		if err != nil {
			return 0, nil, newAPIError(http.StatusInternalServerError, "failed to query coupon")
		}
		if c.Status != model.CouponStatusPublished {
			return 0, nil, newAPIError(http.StatusConflict, "coupon is not live or has been taken down")
		}
		if now < c.StartAt || now > c.EndAt {
			return 0, nil, newAPIError(http.StatusConflict, "coupon is not within its validity period")
		}
		if c.GameId != gameID {
			return 0, nil, newAPIError(http.StatusBadRequest, "coupon does not belong to this game")
		}
		if c.SkuId != "" && c.SkuId != skuID {
			return 0, nil, newAPIError(http.StatusBadRequest, "coupon does not apply to this product")
		}
		if listPrice < c.ThresholdCents {
			return 0, nil, newAPIError(http.StatusBadRequest, "coupon threshold not met")
		}
		// Fetch the caller's own instance by (coupon, user, claimed): coupons
		// held by others are invisible (400 not claimed, without leaking other
		// users' holdings); held by the caller but all locked/used → 409.
		uc, err := l.svcCtx.CouponDB.GetClaimedUserCoupon(id, userID)
		if errors.Is(err, model.ErrUserCouponNotFound) {
			if held, _ := l.svcCtx.CouponDB.CountUserCouponClaims(id, userID); held > 0 {
				return 0, nil, newAPIError(http.StatusConflict, "coupon is already locked or used")
			}
			return 0, nil, newAPIError(http.StatusBadRequest, "coupon not claimed")
		}
		if err != nil {
			return 0, nil, newAPIError(http.StatusInternalServerError, "failed to query claimed coupon")
		}
		disc := couponDiscount(c, listPrice)
		items = append(items, item{coupon: c, uc: uc, disc: disc})
		total += disc
	}
	if len(items) > 1 {
		for _, it := range items {
			if !it.coupon.Stackable {
				return 0, nil, newAPIError(http.StatusBadRequest, "non-stackable coupon cannot be combined with other coupons")
			}
		}
	}
	if total > listPrice {
		total = listPrice
	}
	// Usage budget: per coupon used < total_count (total_count=0 means
	// unlimited)
	for _, it := range items {
		if it.coupon.TotalCount > 0 {
			used, err := l.svcCtx.CouponDB.CountCouponUsed(it.coupon.Id)
			if err != nil {
				return 0, nil, newAPIError(http.StatusInternalServerError, "failed to query coupon usage")
			}
			if used >= it.coupon.TotalCount {
				return 0, nil, newAPIError(http.StatusConflict, "coupon is fully redeemed")
			}
		}
	}
	// Lock coupons (concurrency-safe) + record redemption links; roll back
	// already-locked ones on failure
	locked := make([]int64, 0, len(items))
	for _, it := range items {
		if err := l.svcCtx.CouponDB.LockUserCoupon(it.uc.Id, orderID); err != nil {
			for _, id := range locked {
				_ = l.svcCtx.CouponDB.UnlockUserCoupon(id)
			}
			return 0, nil, newAPIError(http.StatusConflict, "coupon is locked by another order, please retry")
		}
		locked = append(locked, it.uc.Id)
	}
	applied := make([]types.CouponApplied, 0, len(items))
	for i, it := range items {
		snap, _ := json.Marshal(map[string]any{
			"code": it.coupon.Code, "name": it.coupon.Name,
			"discount_type": it.coupon.DiscountType, "discount_value": it.coupon.DiscountValue,
			"threshold_cents": it.coupon.ThresholdCents, "list_price": listPrice,
			"discount_cents": it.disc,
		})
		if err := l.svcCtx.CouponDB.LinkOrderCoupon(&model.CouponOrderLink{
			OrderId: orderID, CouponId: it.coupon.Id, UserCouponId: it.uc.Id,
			DiscountCents: it.disc, Snapshot: string(snap),
		}); err != nil {
			l.Errorf("link coupon order=%s coupon=%d failed: %v", orderID, it.coupon.Id, err)
		}
		applied = append(applied, types.CouponApplied{
			CouponId: it.coupon.Id, Code: it.coupon.Code, DiscountCents: it.disc,
		})
		_ = i
	}
	return total, applied, nil
}

// RedeemOrderCoupons redeems on PAID: the order's locked coupons → used
// (idempotent).
func (l *CouponLogic) RedeemOrderCoupons(orderID string) error {
	return l.svcCtx.CouponDB.MarkCouponUsedByOrder(orderID)
}

// ReturnOrderCoupons returns on refund: the order's used/locked coupons →
// claimed (idempotent).
func (l *CouponLogic) ReturnOrderCoupons(orderID string) error {
	return l.svcCtx.CouponDB.ReturnCouponsByOrder(orderID)
}

func (l *CouponLogic) now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func couponDiscount(c *model.Coupon, listPrice int64) int64 {
	var d int64
	switch c.DiscountType {
	case model.CouponDiscountFixed:
		d = c.DiscountValue
	case model.CouponDiscountPercentBp:
		d = listPrice * c.DiscountValue / 10000
	default:
		d = 0
	}
	if d > listPrice {
		return listPrice
	}
	return d
}

func toCouponView(c *model.Coupon, used int64) types.CouponView {
	return types.CouponView{
		Id: c.Id, Code: c.Code, Name: c.Name, GameId: c.GameId, SkuId: c.SkuId,
		ThresholdCents: c.ThresholdCents, DiscountType: c.DiscountType,
		DiscountValue: c.DiscountValue, Stackable: c.Stackable,
		PerUserLimit: c.PerUserLimit, TotalCount: c.TotalCount,
		StartAt: c.StartAt, EndAt: c.EndAt, Status: c.Status,
		UsedCount: used, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func toUserCouponView(uc *model.UserCoupon, c *model.Coupon) types.UserCouponView {
	return types.UserCouponView{
		Id: uc.Id, CouponId: uc.CouponId, Code: c.Code, Name: c.Name,
		Status: uc.Status, ClaimedAt: uc.ClaimedAt, LockedOrderId: uc.LockedOrderId,
		UsedAt: uc.UsedAt,
	}
}
