package logic

// GP-301 activity foundation: activity config (status/start-end time
// timezone/game/server/channel/audience/trigger conditions/limits/budget/
// stacking/rewards) + published version snapshot (F18).
//
// Lifecycle: draft → published (version snapshot sealed) → disabled → revise
// (back to draft) → publish (new version). **Publishing creates an immutable
// version snapshot**; runtime reads it via current_version, old versions are
// kept for traceability, and after publishing the current config cannot be
// edited (must revise into a new version).
// Server-side config domain (client-provided amounts/rules are not trusted;
// multiplier/discount calculation belongs to GP-302/303/305).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/promotions/internal/notify"
	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"
	"github.com/tappi/tappi/services/promotions/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// ActivityLogic manages the activity config admin surface.
type ActivityLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewActivityLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ActivityLogic {
	return &ActivityLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func actor(ctx context.Context) (int64, string) {
	var userID int64
	var ip string
	if v, ok := ctx.Value("user_id").(int64); ok {
		userID = v
	}
	if v, ok := ctx.Value("client_ip").(string); ok {
		ip = v
	}
	return userID, ip
}

// validate checks the activity config (server-side config domain, client
// amounts/rules are not trusted).
func validate(cfg *types.ActivityConfig) error {
	if strings.TrimSpace(cfg.Name) == "" {
		return newAPIError(http.StatusBadRequest, "activity name is required")
	}
	if strings.TrimSpace(cfg.GameId) == "" {
		return newAPIError(http.StatusBadRequest, "game_id is required")
	}
	if strings.TrimSpace(cfg.Timezone) == "" {
		return newAPIError(http.StatusBadRequest, "timezone is required")
	}
	start, end := strings.TrimSpace(cfg.StartAt), strings.TrimSpace(cfg.EndAt)
	if start == "" || end == "" {
		return newAPIError(http.StatusBadRequest, "start and end times are required")
	}
	if start > end {
		return newAPIError(http.StatusBadRequest, "start time must not be after end time")
	}
	for _, s := range cfg.ServerIds {
		if s <= 0 {
			return newAPIError(http.StatusBadRequest, "server ids must be positive integers")
		}
	}
	if cfg.Limits != nil {
		if v, ok := cfg.Limits["budget_cents"]; ok {
			if cents, ok := v.(float64); ok && cents < 0 {
				return newAPIError(http.StatusBadRequest, "budget must not be negative")
			}
		}
	}
	// GP-302/303 reward specs: multiplier (explicit total/extra semantics),
	// first_purchase, cumulative_recharge (tiers ascending) are validated at
	// draft time; the published snapshot and runtime share the same rules;
	// unknown types are rejected (runtime only knows these three)
	if len(cfg.Rewards) > 0 {
		t, _ := cfg.Rewards["type"].(string)
		switch t {
		case model.RuleTypeMultiplier:
			if _, err := ParseMultiplierSpec(cfg.Rewards); err != nil {
				return err
			}
		case model.RuleTypeFirstPurchase:
			if _, err := ParseFirstPurchaseSpec(cfg.Rewards); err != nil {
				return err
			}
		case model.RuleTypeCumulative:
			if _, err := ParseCumulativeSpec(cfg.Rewards); err != nil {
				return err
			}
		default:
			return newAPIError(http.StatusBadRequest, "rewards type must be multiplier/first_purchase/cumulative_recharge")
		}
	}
	// GP-303 returning-player audience config is validated at draft time
	// (type whitelist + threshold 1..3650, default 30)
	if err := validateAudience(cfg.Audience); err != nil {
		return err
	}
	return nil
}

// Create creates an activity (stored as draft).
func (l *ActivityLogic) Create(req *types.CreateActivityRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := validate(&req.ActivityConfig); err != nil {
		return nil, err
	}
	a := &model.Activity{
		Name: req.Name, GameId: req.GameId, Status: model.ActivityStatusDraft,
		Timezone: req.Timezone, StartAt: req.StartAt, EndAt: req.EndAt,
		Channel: req.Channel, Stackable: req.Stackable, StackGroup: req.StackGroup,
		CreatedBy: userID,
	}
	if a.ServerIds, err = marshalInts(req.ServerIds); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid server_ids config")
	}
	if a.Audience, err = marshalJSON(req.Audience); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid audience config")
	}
	if a.TriggerSpec, err = marshalJSON(req.Trigger); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid trigger config")
	}
	if a.LimitsSpec, err = marshalJSON(req.Limits); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid limits config")
	}
	if a.RewardsSpec, err = marshalJSON(req.Rewards); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid rewards config")
	}
	if err := l.svcCtx.ActivityDB.Create(a); err != nil {
		l.Errorf("create activity failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create activity")
	}
	l.audit(a.Id, userID, role, "activity_create", ip, map[string]any{"name": a.Name, "game_id": a.GameId})
	return &types.ActivityResponse{Activity: toView(a)}, nil
}

// Update updates the activity config (drafts only; published/disabled ones
// must revise into a new version).
func (l *ActivityLogic) Update(req *types.UpdateActivityRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := validate(&req.ActivityConfig); err != nil {
		return nil, err
	}
	existing, err := l.svcCtx.ActivityDB.Get(req.Id)
	if errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	if err != nil {
		l.Errorf("get activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	if existing.Status != model.ActivityStatusDraft {
		return nil, newAPIError(http.StatusConflict, "only drafts can be edited (published/disabled activities must revise first)")
	}
	a := &model.Activity{
		Id: req.Id, Name: req.Name, GameId: req.GameId, Status: model.ActivityStatusDraft,
		Timezone: req.Timezone, StartAt: req.StartAt, EndAt: req.EndAt,
		Channel: req.Channel, Stackable: req.Stackable, StackGroup: req.StackGroup,
	}
	if a.ServerIds, err = marshalInts(req.ServerIds); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid server_ids config")
	}
	if a.Audience, err = marshalJSON(req.Audience); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid audience config")
	}
	if a.TriggerSpec, err = marshalJSON(req.Trigger); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid trigger config")
	}
	if a.LimitsSpec, err = marshalJSON(req.Limits); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid limits config")
	}
	if a.RewardsSpec, err = marshalJSON(req.Rewards); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid rewards config")
	}
	if err := l.svcCtx.ActivityDB.Update(a); err != nil {
		l.Errorf("update activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update activity")
	}
	got, _ := l.svcCtx.ActivityDB.Get(req.Id)
	l.audit(req.Id, userID, role, "activity_update", ip, map[string]any{"name": a.Name})
	return &types.ActivityResponse{Activity: toView(got)}, nil
}

// Publish seals an immutable version snapshot and advances current_version.
func (l *ActivityLogic) Publish(req *types.ActivityPathRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	a, err := l.svcCtx.ActivityDB.Get(req.Id)
	if errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	if err != nil {
		l.Errorf("get activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	if a.Status != model.ActivityStatusDraft {
		return nil, newAPIError(http.StatusConflict, "only drafts can be published (published ones must disable or revise first)")
	}
	version, err := l.svcCtx.ActivityDB.NextVersion(req.Id)
	if err != nil {
		l.Errorf("next version %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to generate version")
	}
	snapshot, _ := json.Marshal(map[string]any{
		"name": a.Name, "game_id": a.GameId, "timezone": a.Timezone,
		"start_at": a.StartAt, "end_at": a.EndAt, "server_ids": unmarshalInts(a.ServerIds),
		"channel": a.Channel, "audience": unmarshalJSON(a.Audience),
		"trigger": unmarshalJSON(a.TriggerSpec), "limits": unmarshalJSON(a.LimitsSpec),
		"stackable": a.Stackable, "stack_group": a.StackGroup,
		"rewards": unmarshalJSON(a.RewardsSpec),
	})
	if err := l.svcCtx.ActivityDB.PublishSnapshot(req.Id, version, string(snapshot), userID); err != nil {
		l.Errorf("publish activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to publish activity")
	}
	got, _ := l.svcCtx.ActivityDB.Get(req.Id)
	l.audit(req.Id, userID, role, "activity_publish", ip, map[string]any{"version": version})
	// GP-306 activity message trigger: after publishing, fan out a
	// notification to the game's reservation audience. Fire-and-forget
	// (notification failures are only logged, never fail the publish);
	// skipped entirely when audience/delivery is not configured.
	l.notifyActivityPublished(got)
	return &types.ActivityResponse{Activity: toView(got)}, nil
}

// notifyActivityPublished sends the GP-306 activity message: audience = the
// game-catalog reservation population (one reservation system also serves
// server-launch reminders/version notices); zero users or a lookup failure
// degrades silently.
func (l *ActivityLogic) notifyActivityPublished(a *model.Activity) {
	if !l.svcCtx.Notify.Enabled() || a == nil || a.GameId == "" {
		return
	}
	userIDs, err := l.svcCtx.Notify.ReservationUsers(a.GameId)
	if err != nil {
		l.Errorf("reservation users for game %s failed: %v", a.GameId, err)
		return
	}
	if len(userIDs) == 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds:  userIDs,
		Type:     "game_activity",
		TargetId: a.Id,
		Content:  "您预约的游戏有新活动「" + a.Name + "」，快来参与吧", // i18n-keep
	})
}

// Disable disables the activity (published only).
func (l *ActivityLogic) Disable(req *types.ActivityPathRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	a, err := l.svcCtx.ActivityDB.Get(req.Id)
	if errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	if err != nil {
		l.Errorf("get activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	if a.Status != model.ActivityStatusPublished {
		return nil, newAPIError(http.StatusConflict, "only published activities can be disabled")
	}
	if err := l.svcCtx.ActivityDB.SetStatus(req.Id, model.ActivityStatusDisabled); err != nil {
		l.Errorf("disable activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to disable activity")
	}
	got, _ := l.svcCtx.ActivityDB.Get(req.Id)
	l.audit(req.Id, userID, role, "activity_disable", ip, nil)
	return &types.ActivityResponse{Activity: toView(got)}, nil
}

// Revise moves the activity back to draft (published/disabled → draft; the
// next publish makes a new version).
func (l *ActivityLogic) Revise(req *types.ActivityPathRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	a, err := l.svcCtx.ActivityDB.Get(req.Id)
	if errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	if err != nil {
		l.Errorf("get activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	if a.Status == model.ActivityStatusDraft {
		return nil, newAPIError(http.StatusConflict, "already a draft")
	}
	if err := l.svcCtx.ActivityDB.SetStatus(req.Id, model.ActivityStatusDraft); err != nil {
		l.Errorf("revise activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to revise to draft")
	}
	got, _ := l.svcCtx.ActivityDB.Get(req.Id)
	l.audit(req.Id, userID, role, "activity_revise", ip, map[string]any{"from": a.Status})
	return &types.ActivityResponse{Activity: toView(got)}, nil
}

// List lists activities (game_id/status filters).
func (l *ActivityLogic) List(req *types.ActivityListRequest, authHeader string) (*types.ActivityListResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.ActivityDB.List(req.GameId, req.Status, 50, 0)
	if err != nil {
		l.Errorf("list activities failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	items := make([]types.ActivityView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toView(r))
	}
	l.audit(0, userID, role, "activity_list", ip, map[string]string{"game_id": req.GameId, "status": req.Status})
	return &types.ActivityListResponse{Items: items}, nil
}

// Get returns activity details.
func (l *ActivityLogic) Get(req *types.ActivityPathRequest, authHeader string) (*types.ActivityResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	a, err := l.svcCtx.ActivityDB.Get(req.Id)
	if errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	if err != nil {
		l.Errorf("get activity %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query activity")
	}
	l.audit(req.Id, userID, role, "activity_view", ip, nil)
	return &types.ActivityResponse{Activity: toView(a)}, nil
}

// Versions lists activity versions (newest first; snapshots are immutable).
func (l *ActivityLogic) Versions(req *types.ActivityPathRequest, authHeader string) (*types.VersionListResponse, error) {
	_, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if _, err := l.svcCtx.ActivityDB.Get(req.Id); errors.Is(err, model.ErrActivityNotFound) {
		return nil, newAPIError(http.StatusNotFound, "activity not found")
	}
	rows, err := l.svcCtx.ActivityDB.ListVersions(req.Id)
	if err != nil {
		l.Errorf("list versions %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	items := make([]types.VersionView, 0, len(rows))
	for _, v := range rows {
		items = append(items, types.VersionView{
			Id: v.Id, ActivityId: v.ActivityId, Version: v.Version,
			Snapshot: unmarshalJSON(v.Snapshot), PublishedBy: v.PublishedBy, PublishedAt: v.PublishedAt,
		})
	}
	return &types.VersionListResponse{Items: items}, nil
}

// ListAudit lists the activity audit log.
func (l *ActivityLogic) ListAudit(activityID int64, authHeader string) (*types.AuditListResponse, error) {
	if _, err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.ActivityDB.ListAudit(activityID, 100)
	if err != nil {
		l.Errorf("list audit failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query audit")
	}
	items := make([]types.AuditView, 0, len(rows))
	for _, a := range rows {
		items = append(items, types.AuditView{
			Id: a.Id, ActivityId: a.ActivityId, ActorId: a.ActorId, ActorRole: a.ActorRole,
			Action: a.Action, Detail: a.Detail, Ip: a.Ip, CreatedAt: a.CreatedAt,
		})
	}
	return &types.AuditListResponse{Items: items}, nil
}

func (l *ActivityLogic) audit(activityID, actorID int64, role, action, ip string, detail any) {
	var detailJSON string
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			detailJSON = string(b)
		}
	}
	_ = l.svcCtx.ActivityDB.LogAudit(&model.ActivityAuditLog{
		ActivityId: activityID, ActorId: actorID, ActorRole: role,
		Action: action, Detail: detailJSON, Ip: ip,
	})
}

func marshalJSON(v map[string]any) (string, error) {
	if v == nil {
		return "{}", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalJSON(s string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return map[string]any{}
	}
	return m
}

func marshalInts(v []int64) (string, error) {
	if len(v) == 0 {
		return "", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalInts(s string) []int64 {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var v []int64
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil
	}
	return v
}

func toView(a *model.Activity) types.ActivityView {
	return types.ActivityView{
		Id: a.Id, Name: a.Name, GameId: a.GameId, Status: a.Status,
		Timezone: a.Timezone, StartAt: a.StartAt, EndAt: a.EndAt,
		ServerIds: unmarshalInts(a.ServerIds), Channel: a.Channel,
		Audience: unmarshalJSON(a.Audience), Trigger: unmarshalJSON(a.TriggerSpec),
		Limits: unmarshalJSON(a.LimitsSpec), Stackable: a.Stackable, StackGroup: a.StackGroup,
		Rewards: unmarshalJSON(a.RewardsSpec), CurrentVersion: a.CurrentVersion,
		CreatedBy: a.CreatedBy, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}
