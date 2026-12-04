package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/tappi/tappi/services/data-panel/internal/httperr"
	"github.com/tappi/tappi/services/data-panel/internal/svc"
	"github.com/tappi/tappi/services/data-panel/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// PartnerLogic partner self-service data face (GP-404 F12): partner role + partner_id
// bound by game-catalog; data is row-level isolated by partner_id (only events under the
// caller are counted). Role authority lives in game-catalog /me (data-panel does not copy
// role data); if the catalog is unreachable, fail closed—no attribution, no data.
type PartnerLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPartnerLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PartnerLogic {
	return &PartnerLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Query aggregates events under the caller by type within the period (register/active/download/paid).
// The row-level isolation key prefers the game ids owned via game-catalog (single source of truth
// for game→partner ownership, so platform-level events such as register/active/download without
// partner_id are still attributed correctly by game); when the caller has no games, it falls back
// to partner_id matching.
func (l *PartnerLogic) Query(req *types.AnalyticsPartnerReq) (*types.AnalyticsPartnerResp, error) {
	partnerID, authHeader, err := l.requirePartner()
	if err != nil {
		return nil, err
	}
	from, to, err := normalizeBounds(req.From, req.To)
	if err != nil {
		return nil, err
	}
	gameIds := l.ownGameIDs(authHeader, partnerID)
	rows, err := l.svcCtx.AnalyticsSvc.PartnerOverview(from, to, partnerID, gameIds)
	if err != nil {
		return nil, httperr.Internal("failed to aggregate partner data")
	}
	items := make([]types.AnalyticsTypeCount, 0, len(rows))
	for _, r := range rows {
		items = append(items, types.AnalyticsTypeCount{
			EventType: r.EventType, Events: r.Events, Users: r.Users, AmountCents: r.Amount,
		})
	}
	return &types.AnalyticsPartnerResp{From: from, To: to, PartnerId: partnerID, Items: items}, nil
}

// Trend partner self-service daily/weekly trend (GP-404): event counts and deduplicated
// users aggregated by day or ISO week, with the same row-level isolation as Query.
// granularity accepts only day|week (default day). Week bucketing is merged on the Go side
// (SQL week functions differ by dialect); event counts accumulate per day, users are
// deduplicated per week—summing daily users would double-count users active on multiple days.
func (l *PartnerLogic) Trend(req *types.AnalyticsPartnerTrendReq) (*types.AnalyticsPartnerTrendResp, error) {
	partnerID, authHeader, err := l.requirePartner()
	if err != nil {
		return nil, err
	}
	granularity := strings.TrimSpace(req.Granularity)
	if granularity == "" {
		granularity = "day"
	}
	if granularity != "day" && granularity != "week" {
		return nil, httperr.BadRequest("granularity must be day or week")
	}
	from, to, err := normalizeBounds(req.From, req.To)
	if err != nil {
		return nil, err
	}
	gameIds := l.ownGameIDs(authHeader, partnerID)
	rows, err := l.svcCtx.AnalyticsSvc.PartnerDailyTrend(from, to, partnerID, gameIds)
	if err != nil {
		return nil, httperr.Internal("failed to aggregate partner trend")
	}

	resp := &types.AnalyticsPartnerTrendResp{
		From: from, To: to, PartnerId: partnerID, Granularity: granularity,
		Items: make([]types.AnalyticsTrendPoint, 0, len(rows)),
	}
	if granularity == "day" {
		for _, r := range rows {
			resp.Items = append(resp.Items, types.AnalyticsTrendPoint{
				Bucket: r.Day, Events: r.Events, Users: r.Users,
			})
		}
		return resp, nil
	}

	// Week: event counts accumulate per day into the owning ISO week; users are deduplicated per week ((day,user) pair set)
	type weekAgg struct {
		events int64
		users  int64
	}
	weeks := make(map[string]*weekAgg)
	for _, r := range rows {
		wk, err := isoWeekStart(r.Day)
		if err != nil {
			continue
		}
		agg, ok := weeks[wk]
		if !ok {
			agg = &weekAgg{}
			weeks[wk] = agg
		}
		agg.events += r.Events
	}
	pairs, err := l.svcCtx.AnalyticsSvc.PartnerDailyActiveUsers("", from, to, partnerID, gameIds)
	if err != nil {
		return nil, httperr.Internal("failed to aggregate partner trend")
	}
	userWeeks := make(map[int64]map[string]bool)
	for _, p := range pairs {
		wk, err := isoWeekStart(p.Day)
		if err != nil {
			continue
		}
		set, ok := userWeeks[p.UserId]
		if !ok {
			set = map[string]bool{}
			userWeeks[p.UserId] = set
		}
		set[wk] = true
	}
	for _, set := range userWeeks {
		for wk := range set {
			if agg, ok := weeks[wk]; ok {
				agg.users++
			}
		}
	}
	keys := make([]string, 0, len(weeks))
	for k := range weeks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, wk := range keys {
		agg := weeks[wk]
		resp.Items = append(resp.Items, types.AnalyticsTrendPoint{
			Bucket: wk, Events: agg.events, Users: agg.users,
		})
	}
	return resp, nil
}

// Retention partner self-service retention (GP-404): shares retentionParams and
// computeCohorts with the admin-side /analytics/retention (single source of truth,
// no second algorithm), isolating rows only by partner_id (gameIds first, partner_id fallback).
func (l *PartnerLogic) Retention(req *types.AnalyticsPartnerRetentionReq) (*types.AnalyticsPartnerRetentionResp, error) {
	partnerID, authHeader, err := l.requirePartner()
	if err != nil {
		return nil, err
	}
	eventType, window, from, to, err := retentionParams(req.EventType, req.Window, req.From, req.To)
	if err != nil {
		return nil, err
	}
	gameIds := l.ownGameIDs(authHeader, partnerID)
	pairs, err := l.svcCtx.AnalyticsSvc.PartnerDailyActiveUsers(eventType, from, to, partnerID, gameIds)
	if err != nil {
		return nil, httperr.Internal("failed to aggregate partner retention")
	}
	return &types.AnalyticsPartnerRetentionResp{
		EventType: eventType, From: from, To: to, Window: window, PartnerId: partnerID,
		Cohorts: computeCohorts(pairs, window),
	}, nil
}

// ByGame partner self-service per-game drill-down (GP-404): per-event-type details for each
// owned game (event count/deduplicated users/paid amount), with the same row-level isolation
// as Query. When the caller has no games, events matched by partner_id fallback are also
// listed grouped by game_id.
func (l *PartnerLogic) ByGame(req *types.AnalyticsPartnerByGameReq) (*types.AnalyticsPartnerByGameResp, error) {
	partnerID, authHeader, err := l.requirePartner()
	if err != nil {
		return nil, err
	}
	from, to, err := normalizeBounds(req.From, req.To)
	if err != nil {
		return nil, err
	}
	gameIds := l.ownGameIDs(authHeader, partnerID)
	rows, err := l.svcCtx.AnalyticsSvc.PartnerByGame(from, to, partnerID, gameIds)
	if err != nil {
		return nil, httperr.Internal("failed to aggregate partner per-game details")
	}
	resp := &types.AnalyticsPartnerByGameResp{
		From: from, To: to, PartnerId: partnerID,
		Games: make([]types.AnalyticsPartnerGame, 0),
	}
	byGame := make(map[string]*types.AnalyticsPartnerGame)
	order := make([]string, 0)
	for _, r := range rows {
		g, ok := byGame[r.GameId]
		if !ok {
			g = &types.AnalyticsPartnerGame{GameId: r.GameId}
			byGame[r.GameId] = g
			order = append(order, r.GameId)
		}
		g.Items = append(g.Items, types.AnalyticsTypeCount{
			EventType: r.EventType, Events: r.Events, Users: r.Users, AmountCents: r.Amount,
		})
	}
	sort.Strings(order)
	for _, gid := range order {
		resp.Games = append(resp.Games, *byGame[gid])
	}
	return resp, nil
}

// requirePartner role guard: must be the game-catalog partner role with a bound partner id
// (non-partner or unbound → 403; catalog unreachable → 502). Returns authHeader for reuse by
// /partner/games (same authority source, token is not revalidated).
func (l *PartnerLogic) requirePartner() (int64, string, error) {
	authHeader := ""
	if v, ok := l.ctx.Value("auth_header").(string); ok {
		authHeader = v
	}
	role, partnerID, err := partnerRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return 0, "", httperr.New(http.StatusBadGateway, 50200, "role service unavailable")
	}
	if role != "partner" {
		return 0, "", httperr.Forbidden("partner only")
	}
	if partnerID <= 0 {
		return 0, "", httperr.Forbidden("current account is not bound to a partner")
	}
	return partnerID, authHeader, nil
}

// ownGameIDs fetches the game ids owned by the caller (game-catalog is the ownership authority;
// empty = no games owned). On query failure it returns empty (falls back to partner_id), without
// blocking the self-service query.
func (l *PartnerLogic) ownGameIDs(authHeader string, partnerID int64) []string {
	cfg := l.svcCtx.Config.GameCatalog
	if cfg.BaseURL == "" {
		return nil
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5000
	}
	hc := &http.Client{Timeout: time.Millisecond * time.Duration(timeout)}
	req, err := http.NewRequestWithContext(l.ctx, http.MethodGet,
		strings.TrimRight(cfg.BaseURL, "/")+"/partner/games", nil)
	if err != nil {
		return nil
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := hc.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return nil
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	var list struct {
		Games []struct {
			GameId string `json:"game_id"`
			Id     string `json:"id"`
		} `json:"games"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	out := make([]string, 0, len(list.Games))
	for _, g := range list.Games {
		id := strings.TrimSpace(g.GameId)
		if id == "" {
			id = strings.TrimSpace(g.Id)
		}
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

// partnerRole reads the platform role and partner ownership via game-catalog GET /me (single source of truth).
func partnerRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (string, int64, error) {
	cfg := svcCtx.Config.GameCatalog
	if cfg.BaseURL == "" {
		return "", 0, fmt.Errorf("game catalog base url is empty")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5000
	}
	hc := &http.Client{Timeout: time.Millisecond * time.Duration(timeout)}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.BaseURL, "/")+"/me", nil)
	if err != nil {
		return "", 0, err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("game-catalog /me status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	var me struct {
		Role      string `json:"role"`
		PartnerId int64  `json:"partner_id"`
	}
	if err := json.Unmarshal(raw, &me); err != nil {
		return "", 0, fmt.Errorf("decode /me: %w", err)
	}
	return me.Role, me.PartnerId, nil
}
