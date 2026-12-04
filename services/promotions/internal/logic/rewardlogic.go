package logic

// GP-302 multiplier reward evaluation: payments pushes the order fact after
// the order is PAID (S2S signed); this service matches activities against
// the published version snapshot, computes base/extra/total quantities on
// the server per multiplier semantics (total/extra), and writes the reward
// ledger ((order_id, activity_id) unique idempotency). The base quantity
// comes from the server-side product config carried with the order fact,
// the client is not trusted; granted currency does not enter the
// revenue-share base (GP-205 paid-amount convention unchanged).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/analytics"
	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"
	"github.com/tappi/tappi/services/promotions/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Evaluation request header: X-Reward-Signature = hex(HMAC-SHA256(secret,
// rawBody)); signature verification precedes parsing; missing secret is
// fail-closed (403, same as the payments delivery seam).
const rewardSignatureHeader = "X-Reward-Signature"

// RewardLogic is the reward evaluation logic.
type RewardLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewRewardLogic constructs a RewardLogic.
func NewRewardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RewardLogic {
	return &RewardLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Evaluate evaluates activity rewards for one order (idempotent: replaying
// the same order returns the already-granted facts without granting again).
func (l *RewardLogic) Evaluate(rawBody []byte, signature string) (*types.RewardEvaluateResponse, error) {
	secret := l.svcCtx.Config.Reward.Secret
	if strings.TrimSpace(secret) == "" {
		return nil, newAPIError(http.StatusForbidden, "reward evaluation secret not configured (fail-closed)")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(strings.ToLower(strings.TrimSpace(signature)))) {
		return nil, newAPIError(http.StatusForbidden, "invalid evaluation signature")
	}

	var req types.RewardEvaluateRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "failed to parse evaluation request")
	}
	if strings.TrimSpace(req.OrderId) == "" {
		return nil, newAPIError(http.StatusBadRequest, "order id cannot be empty")
	}
	if strings.TrimSpace(req.GameId) == "" {
		return nil, newAPIError(http.StatusBadRequest, "game id cannot be empty")
	}
	if req.PaidCents < 0 || req.BaseQuantity < 0 {
		return nil, newAPIError(http.StatusBadRequest, "paid amount/base quantity cannot be negative")
	}
	paidAt := strings.TrimSpace(req.PaidAt)
	if paidAt == "" {
		paidAt = time.Now().UTC().Format(time.RFC3339)
	}

	resp := &types.RewardEvaluateResponse{OrderId: req.OrderId}

	// Hits: published version snapshots (mutable draft rows are not read).
	// The revocation pass recomputes against the latest cumulative net
	// amount, which the replay path also needs, so load first.
	published, err := l.svcCtx.ActivityDB.ListPublishedSnapshots(req.GameId)
	if err != nil {
		l.Errorf("list published activities game=%s failed: %v", req.GameId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activities")
	}

	// Idempotent replay: when ledger rows already exist for this order,
	// return the already-granted facts directly (no granting again)
	existing, err := l.svcCtx.RewardDB.ListGrants(0, req.OrderId, "", "")
	if err != nil {
		l.Errorf("list grants order=%s failed: %v", req.OrderId, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query reward ledger")
	}
	if len(existing) > 0 {
		resp.Replay = true
		for i := range existing {
			resp.Grants = append(resp.Grants, toGrantView(&existing[i]))
		}
		// Replay also runs the revocation pass (orders requeued by the
		// refund executor already have ledger rows; revocation is
		// recomputed against the latest cumulative net amount)
		revoked, err := l.revokeBelowThresholds(req, published)
		if err != nil {
			return nil, err
		}
		resp.Revoked = revoked
		l.audit(req, "reward_evaluate_replay", map[string]any{
			"grants": len(existing), "revoked": len(revoked),
		})
		return resp, nil
	}
	skipped := map[int64]string{}
	var cands []*candidate
	for _, p := range published {
		cfg, err := parseSnapshot(p.Snapshot)
		if err != nil {
			l.Errorf("parse snapshot activity=%d: %v", p.ActivityId, err)
			continue
		}
		if err := matchTarget(cfg, req.GameId, req.ServerId, req.Channel, l.playerSegment(cfg, req)); err != nil {
			continue
		}
		if !periodCovers(cfg, paidAt) {
			continue
		}
		trg, err := parseTrigger(snapshotMap(cfg, "trigger"))
		if err != nil {
			skipped[p.ActivityId] = "trigger-invalid"
			continue
		}
		if req.PaidCents < trg.MinAmountCents {
			continue
		}
		lim, err := parseLimits(snapshotMap(cfg, "limits"))
		if err != nil {
			skipped[p.ActivityId] = "limits-invalid"
			continue
		}
		base := candidate{
			ActivityId: p.ActivityId, Version: p.Version, Config: cfg,
			Trigger: trg, Limits: lim,
			Stackable:    snapshotBool(cfg, "stackable"),
			StackGroup:   snapshotString(cfg, "stack_group"),
			BaseQuantity: req.BaseQuantity,
		}
		rewards := snapshotMap(cfg, "rewards")
		switch t, _ := rewards["type"].(string); t {
		case model.RuleTypeMultiplier:
			spec, err := ParseMultiplierSpec(rewards)
			if err != nil || spec == nil {
				continue
			}
			c := base
			c.RuleType, c.Spec = t, spec
			c.ExtraQuantity = spec.bonusQuantity(req.BaseQuantity)
			cands = append(cands, &c)
		case model.RuleTypeFirstPurchase:
			// GP-303 first purchase: participates only when the order fact
			// first_purchase=true
			if !req.FirstPurchase {
				continue
			}
			spec, err := ParseFirstPurchaseSpec(rewards)
			if err != nil || spec == nil {
				continue
			}
			c := base
			c.RuleType, c.First = t, spec
			c.ExtraQuantity = spec.ExtraQuantity
			cands = append(cands, &c)
		case model.RuleTypeCumulative:
			// GP-303 cumulative recharge: one candidate per reached
			// threshold (Milestone = threshold index)
			spec, err := ParseCumulativeSpec(rewards)
			if err != nil || spec == nil {
				continue
			}
			for i, th := range spec.Thresholds {
				if req.CumulativeCents < th.Cents {
					continue
				}
				c := base
				c.RuleType, c.Cumulative = t, spec
				c.Milestone = int64(i)
				c.ExtraQuantity = th.ExtraQuantity
				cands = append(cands, &c)
			}
		}
	}

	winners, excluded := resolveStack(cands)
	for id, reason := range excluded {
		skipped[id] = reason
	}
	for _, w := range winners {
		// Zero bonus is not written to the ledger (a meaningless empty grant)
		if w.ExtraQuantity <= 0 {
			skipped[w.ActivityId] = "zero-bonus"
			continue
		}
		// GP-303 first purchase fallback (late-arriving duplicate first
		// purchase basis): skip when first purchase was already granted for
		// this account and activity (first come first served, auditable;
		// covers the extreme case of the order fact misjudging double true)
		if w.RuleType == model.RuleTypeFirstPurchase {
			n, err := l.svcCtx.RewardDB.CountGrantsByUserRule(w.ActivityId, req.AccountId, model.RuleTypeFirstPurchase)
			if err != nil {
				l.Errorf("count first purchase grants activity=%d failed: %v", w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query first purchase grants")
			}
			if n > 0 {
				skipped[w.ActivityId] = "first-purchase-already-granted"
				continue
			}
		}
		// GP-303 cumulative recharge threshold idempotency is scoped to
		// account + activity + threshold (not order scoped): skip when this
		// threshold already has a granted row for this account and activity
		// (no granting again across orders; can re-grant after revocation
		// — ListGrantedCumulativeMilestones returns granted only). The scan
		// loop within one instance is consumed serially, so the
		// application-level check has no concurrency window.
		if w.RuleType == model.RuleTypeCumulative {
			already, err := l.svcCtx.RewardDB.ListGrantedCumulativeMilestones(w.ActivityId, req.AccountId)
			if err != nil {
				l.Errorf("list cumulative grants activity=%d failed: %v", w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query cumulative recharge ledger")
			}
			hit := false
			for _, g := range already {
				if g.Milestone == w.Milestone {
					hit = true
					break
				}
			}
			if hit {
				skipped[w.ActivityId] = "milestone-already-granted"
				continue
			}
		}
		// Usage limit consumption (per_user_count / global_count;
		// budget_cents is deducted at runtime)
		if w.Limits.PerUserCount > 0 {
			n, err := l.svcCtx.RewardDB.CountGrantsByUser(w.ActivityId, req.AccountId)
			if err != nil {
				l.Errorf("count user grants activity=%d failed: %v", w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query usage limits")
			}
			if n >= w.Limits.PerUserCount {
				skipped[w.ActivityId] = "per-user-limit-reached"
				continue
			}
		}
		if w.Limits.GlobalCount > 0 {
			n, err := l.svcCtx.RewardDB.CountGrantsByActivity(w.ActivityId)
			if err != nil {
				l.Errorf("count activity grants failed: %v", w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query usage limits")
			}
			if n >= w.Limits.GlobalCount {
				skipped[w.ActivityId] = "global-limit-reached"
				continue
			}
		}
		// Budget consumption (GP-301 limits.budget_cents deducted at
		// runtime): skip when the deduplicated sum of paid amounts in the
		// granted ledger + this order's paid amount exceeds the budget
		// (budget exhausted). Granted thresholds on the cumulative net
		// amount that were revoked by refunds no longer count, i.e. the
		// budget is released accordingly.
		if w.Limits.BudgetCents > 0 {
			spent, err := l.svcCtx.RewardDB.SumGrantedPaidCents(w.ActivityId)
			if err != nil {
				l.Errorf("sum budget spent activity=%d failed: %v", w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query budget")
			}
			if spent+req.PaidCents > w.Limits.BudgetCents {
				skipped[w.ActivityId] = "budget-exhausted"
				continue
			}
		}
		g := &model.RewardGrant{
			OrderId: req.OrderId, ActivityId: w.ActivityId, ActivityVersion: w.Version,
			GameId: req.GameId, ServerId: req.ServerId, RoleId: req.RoleId,
			AccountId: req.AccountId, SkuId: req.SkuId,
			PaidCents: req.PaidCents, Currency: req.Currency,
			BaseQuantity:  req.BaseQuantity,
			ExtraQuantity: w.ExtraQuantity,
			TotalQuantity: req.BaseQuantity + w.ExtraQuantity,
			RuleType:      w.RuleType, Milestone: w.Milestone,
			Status:    model.RewardStatusGranted,
			Snapshot:  buildGrantSnapshot(req, paidAt, w),
			GrantedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if w.Spec != nil {
			g.RateMode, g.RateBp = w.Spec.Mode, w.Spec.RateBp
		}
		created, err := l.svcCtx.RewardDB.InsertGrant(g)
		if err != nil {
			l.Errorf("insert grant order=%s activity=%d failed: %v", req.OrderId, w.ActivityId, err)
			return nil, newAPIError(http.StatusInternalServerError, "failed to write reward ledger")
		}
		if created {
			resp.Grants = append(resp.Grants, toGrantView(g))
			// GP-402/F24: reward-granted fact event (activity impact
			// aggregation key). event_id is derived from order + activity,
			// so evaluation replays count only once; the amount is taken
			// from the order fact (PaidCents), hence the activity impact
			// basis = the sum of paid amounts of orders corresponding to
			// this activity's grants (driven GMV).
			l.emitRewardGranted(req, g)
		} else if w.Milestone == 0 {
			// Concurrent same-order replay: return the persisted facts
			// (idempotent)
			row, err := l.svcCtx.RewardDB.GetGrant(req.OrderId, w.ActivityId)
			if err != nil {
				l.Errorf("get grant order=%s activity=%d failed: %v", req.OrderId, w.ActivityId, err)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query reward ledger")
			}
			resp.Grants = append(resp.Grants, toGrantView(row))
		} else {
			// Cumulative recharge threshold already granted by another
			// order: do not grant again for this order
			skipped[w.ActivityId] = "milestone-already-granted"
		}
	}

	// GP-303 refund revocation pass: recompute granted thresholds against
	// the pushed cumulative net amount, set revoked when dropped below
	// (the snapshot keeps the original grant facts; consumption before
	// revocation is not traced back)
	revoked, err := l.revokeBelowThresholds(req, published)
	if err != nil {
		return nil, err
	}
	resp.Revoked = revoked

	for id, reason := range skipped {
		resp.Skipped = append(resp.Skipped, types.RewardSkip{ActivityId: id, Reason: reason})
	}
	l.audit(req, "reward_evaluate", map[string]any{
		"grants": len(resp.Grants), "skipped": len(resp.Skipped),
		"revoked":    len(resp.Revoked),
		"paid_cents": req.PaidCents, "base_quantity": req.BaseQuantity,
		"first_purchase": req.FirstPurchase, "cumulative_cents": req.CumulativeCents,
	})
	return resp, nil
}

// playerSegment computes the player audience label from this activity's
// perspective. Plain targeting (audience.type not returning) uses the
// audience_type carried on the evaluation request directly; returning
// (GP-303) is computed by this service's decision source: previously active
// and absent for >= the activity threshold since last active → "returning",
// otherwise empty (no label by default = matchTarget fail-closed, no hit).
// Missing records/parse failures in the decision source never hit (prefer
// under-granting over wrong grants).
func (l *RewardLogic) playerSegment(cfg map[string]any, req types.RewardEvaluateRequest) string {
	if t, _ := snapshotMap(cfg, "audience")["type"].(string); t != AudienceReturning {
		return req.AudienceType
	}
	label, err := l.returningLabel(req.AccountId, req.GameId, cfg)
	if err != nil {
		return ""
	}
	return label
}

// returningLabel decides returning: the last-active timestamp of the
// account x game activity record (at report time previous = the old last,
// i.e. the most recent activity "before this return") is >= threshold days
// ago → returning.
func (l *RewardLogic) returningLabel(accountID, gameID string, cfg map[string]any) (string, error) {
	act, err := l.svcCtx.ActivityPlayer.GetPlayerActivity(accountID, gameID)
	if err == model.ErrPlayerActivityNotFound {
		return "", nil // no history at all = first seen, not returning
	}
	if err != nil {
		l.Errorf("get player activity account=%s game=%s failed: %v", accountID, gameID, err)
		return "", newAPIError(http.StatusInternalServerError, "failed to query player activity")
	}
	if strings.TrimSpace(act.PreviousActiveAt) == "" {
		return "", nil // only one activity record = never absent yet
	}
	prev, err := time.Parse(time.RFC3339Nano, act.PreviousActiveAt)
	if err != nil {
		return "", nil // parse failure fail-closed: not returning
	}
	threshold := time.Duration(returningThresholdDays(cfg)) * 24 * time.Hour
	if time.Since(prev) >= threshold {
		return AudienceReturning, nil
	}
	return "", nil
}

// emitRewardGranted GP-402/F24: emits the reward_granted fact event to the
// data panel. activity_id is the activity impact aggregation key, the
// amount is taken from the order fact (req.PaidCents): activity impact =
// the sum of paid amounts of orders corresponding to this activity's grants
// (driven GMV). AccountId is a string; non-numeric accounts are treated as
// anonymous (does not affect activity impact counts and GMV).
// fire-and-forget.
func (l *RewardLogic) emitRewardGranted(req types.RewardEvaluateRequest, g *model.RewardGrant) {
	if l.svcCtx.AnalyticsSvc == nil || !l.svcCtx.AnalyticsSvc.Enabled() {
		return
	}
	l.svcCtx.AnalyticsSvc.Emit(analytics.Event{
		EventId:     "reward_granted:" + req.OrderId + ":" + strconv.FormatInt(g.ActivityId, 10),
		EventType:   analytics.EventRewardGranted,
		UserId:      analytics.UserIDOf(req.AccountId),
		GameId:      req.GameId,
		ActivityId:  g.ActivityId,
		OrderId:     req.OrderId,
		AmountCents: req.PaidCents,
		Currency:    req.Currency,
		OccurredAt:  g.GrantedAt,
	})
}

// revokeBelowThresholds GP-303 refund revocation: iterates all published
// cumulative recharge activities of the game (revocation is scoped to
// account + game, not limited to this order's hit set), sets revoked when
// the cumulative net amount drops below a granted threshold (the snapshot
// keeps the original grant facts; consumption before revocation is not
// traced back).
func (l *RewardLogic) revokeBelowThresholds(req types.RewardEvaluateRequest, published []model.PublishedActivity) ([]types.RewardGrantView, error) {
	var revoked []types.RewardGrantView
	for _, p := range published {
		cfg, err := parseSnapshot(p.Snapshot)
		if err != nil {
			continue
		}
		if t, _ := snapshotMap(cfg, "rewards")["type"].(string); t != model.RuleTypeCumulative {
			continue
		}
		spec, err := ParseCumulativeSpec(snapshotMap(cfg, "rewards"))
		if err != nil || spec == nil {
			continue
		}
		granted, err := l.svcCtx.RewardDB.ListGrantedCumulativeMilestones(p.ActivityId, req.AccountId)
		if err != nil {
			l.Errorf("list cumulative grants activity=%d failed: %v", p.ActivityId, err)
			return nil, newAPIError(http.StatusInternalServerError, "failed to query cumulative recharge ledger")
		}
		for i := range granted {
			g := granted[i]
			if int(g.Milestone) >= len(spec.Thresholds) {
				continue
			}
			if req.CumulativeCents < spec.Thresholds[g.Milestone].Cents {
				if err := l.svcCtx.RewardDB.MarkGrantRevoked(g.Id); err != nil {
					l.Errorf("revoke grant id=%d failed: %v", g.Id, err)
					return nil, newAPIError(http.StatusInternalServerError, "failed to revoke grant")
				}
				g.Status = model.RewardStatusRevoked
				revoked = append(revoked, toGrantView(&g))
			}
		}
	}
	return revoked, nil
}

// buildGrantSnapshot freezes the order + reward snapshot (hit activity
// version, rule semantics, computation details, target) — later activity/
// product changes do not alter old ledger rows.
func buildGrantSnapshot(req types.RewardEvaluateRequest, paidAt string, w *candidate) string {
	rule := map[string]any{"type": w.RuleType}
	computation := map[string]any{
		"base_quantity":  req.BaseQuantity,
		"extra_quantity": w.ExtraQuantity,
		"total_quantity": req.BaseQuantity + w.ExtraQuantity,
	}
	switch w.RuleType {
	case model.RuleTypeMultiplier:
		formulas := map[string]string{
			ModeTotal: "extra = base x (rate_bp - 10000) / 10000",
			ModeExtra: "extra = base x rate_bp / 10000",
		}
		rule["mode"], rule["rate_bp"] = w.Spec.Mode, w.Spec.RateBp
		rule["formula"] = formulas[w.Spec.Mode]
	case model.RuleTypeFirstPurchase:
		rule["extra_quantity"] = w.First.ExtraQuantity
		rule["first_purchase"] = true
	case model.RuleTypeCumulative:
		th := w.Cumulative.Thresholds[w.Milestone]
		rule["threshold_cents"] = th.Cents
		rule["milestone"] = w.Milestone
		computation["cumulative_cents"] = req.CumulativeCents
	}
	snap, _ := json.Marshal(map[string]any{
		"activity": map[string]any{
			"id": w.ActivityId, "version": w.Version,
			"name": snapshotString(w.Config, "name"),
		},
		"rule":        rule,
		"computation": computation,
		"order": map[string]any{
			"order_id": req.OrderId, "account_id": req.AccountId,
			"server_id": req.ServerId, "role_id": req.RoleId,
			"sku_id": req.SkuId, "product_id": req.ProductId,
			"channel": req.Channel, "paid_cents": req.PaidCents,
			"currency": req.Currency, "paid_at": paidAt,
		},
		"stack": map[string]any{
			"stackable": w.Stackable, "stack_group": w.StackGroup,
		},
	})
	return string(snap)
}

// ListGrants queries the grant ledger on the admin side (role resolved
// authoritatively via /me).
func (l *RewardLogic) ListGrants(req *types.RewardGrantListRequest, authHeader string) (*types.RewardGrantListResponse, error) {
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	userID, ip := actor(l.ctx)
	rows, err := l.svcCtx.RewardDB.ListGrants(req.ActivityId, req.OrderId, req.GameId, req.AccountId)
	if err != nil {
		l.Errorf("list reward grants failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query reward ledger")
	}
	views := make([]types.RewardGrantView, 0, len(rows))
	for i := range rows {
		views = append(views, toGrantView(&rows[i]))
	}
	detail, _ := json.Marshal(map[string]any{
		"activity_id": req.ActivityId, "order_id": req.OrderId,
		"game_id": req.GameId, "account_id": req.AccountId, "count": len(views),
	})
	_ = l.svcCtx.ActivityDB.LogAudit(&model.ActivityAuditLog{
		ActivityId: 0, ActorId: userID, ActorRole: role,
		Action: "reward_grant_list", Detail: string(detail), Ip: ip,
	})
	return &types.RewardGrantListResponse{Grants: views}, nil
}

func toGrantView(g *model.RewardGrant) types.RewardGrantView {
	return types.RewardGrantView{
		Id: g.Id, OrderId: g.OrderId, ActivityId: g.ActivityId,
		ActivityVersion: g.ActivityVersion, GameId: g.GameId,
		ServerId: g.ServerId, RoleId: g.RoleId, AccountId: g.AccountId,
		SkuId: g.SkuId, PaidCents: g.PaidCents, Currency: g.Currency,
		BaseQuantity: g.BaseQuantity, ExtraQuantity: g.ExtraQuantity,
		TotalQuantity: g.TotalQuantity, RateMode: g.RateMode, RateBp: g.RateBp,
		RuleType: g.RuleType, Milestone: g.Milestone,
		Status: g.Status, Snapshot: json.RawMessage(g.Snapshot),
		GrantedAt: g.GrantedAt,
	}
}

// audit records an evaluation audit (global audit with activity_id=0,
// detail carries the order id for searchability).
func (l *RewardLogic) audit(req types.RewardEvaluateRequest, action string, detail map[string]any) {
	userID, ip := actor(l.ctx)
	detail["order_id"] = req.OrderId
	detail["game_id"] = req.GameId
	detailJSON, _ := json.Marshal(detail)
	_ = l.svcCtx.ActivityDB.LogAudit(&model.ActivityAuditLog{
		ActivityId: 0, ActorId: userID, ActorRole: "internal",
		Action: action, Detail: string(detailJSON), Ip: ip,
	})
}
