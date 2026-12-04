package logic

// GP-304 gift pack domain: pack display (config + stock + already claimed),
// code stock (import/issue/redemption), claim records (per_user limit +
// idempotency key). In-game redemption boundary: a claim produces a claim
// record and (for code packs) a redemption code; actual content delivery
// belongs to the game server seam (the GP-203-style signed callback, where
// the game server calls /internal/gift-pack-redemptions to mark used) or
// Courier /v1/cdk (Frozen v1, idempotent by account+code) — Courier F62 is
// delivered, but wiring the Spawn→Courier cdk/mail client is a separate
// step, see todo (unimplemented capabilities are not marked done).
//
// Admin-surface roles are decided authoritatively via game-catalog /me; the
// player side only needs the platform JWT. Claim-limit concurrency safety:
// slot claim_index = existing count + 1, and UNIQUE(pack_id, account_id,
// claim_index) prevents over-claiming; the idempotency anchor
// UNIQUE(pack_id, account_id, request_id) prevents duplicates on resubmit.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"
	"github.com/tappi/tappi/services/promotions/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// GiftPackLogic implements gift pack logic.
type GiftPackLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGiftPackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GiftPackLogic {
	return &GiftPackLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// validatePack validates a draft config (server-side config domain).
func validatePack(cfg *types.GiftPackConfig) error {
	if strings.TrimSpace(cfg.Name) == "" {
		return newAPIError(http.StatusBadRequest, "gift pack name is required")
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
	if cfg.PerUserLimit <= 0 {
		return newAPIError(http.StatusBadRequest, "per_user_limit must be a positive integer")
	}
	if cfg.TotalLimit < 0 {
		return newAPIError(http.StatusBadRequest, "total_limit must not be negative (0 means unlimited)")
	}
	for _, s := range cfg.ServerIds {
		if s <= 0 {
			return newAPIError(http.StatusBadRequest, "server ids must be positive integers")
		}
	}
	if len(cfg.Content) == 0 {
		return newAPIError(http.StatusBadRequest, "gift pack content is required")
	}
	return nil
}

func (l *GiftPackLogic) Create(req *types.CreateGiftPackRequest, authHeader string) (*types.GiftPackResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := validatePack(&req.GiftPackConfig); err != nil {
		return nil, err
	}
	p := &model.GiftPack{
		Name: req.Name, GameId: req.GameId, Description: req.Description,
		Status: model.GiftPackStatusDraft, Timezone: req.Timezone,
		StartAt: req.StartAt, EndAt: req.EndAt, Channel: req.Channel,
		PerUserLimit: req.PerUserLimit, TotalLimit: req.TotalLimit, CodeRequired: req.CodeRequired,
		CreatedBy: userID,
	}
	if p.ServerIds, err = marshalInts(req.ServerIds); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid server_ids config")
	}
	if p.Audience, err = marshalJSON(req.Audience); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid audience config")
	}
	if p.Content, err = marshalJSON(req.Content); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid gift pack content")
	}
	if err := l.svcCtx.GiftPackDB.Create(p); err != nil {
		l.Errorf("create gift pack failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create gift pack")
	}
	l.packAudit(p.Id, userID, role, "gift_pack_create", ip, map[string]any{"name": p.Name})
	got, _ := l.svcCtx.GiftPackDB.Get(p.Id)
	return &types.GiftPackResponse{GiftPack: toPackView(got)}, nil
}

func (l *GiftPackLogic) Update(req *types.UpdateGiftPackRequest, authHeader string) (*types.GiftPackResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := validatePack(&req.GiftPackConfig); err != nil {
		return nil, err
	}
	existing, err := l.svcCtx.GiftPackDB.Get(req.Id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if existing.Status != model.GiftPackStatusDraft {
		return nil, newAPIError(http.StatusConflict, "only drafts can be edited (published/disabled packs must revise first)")
	}
	p := &model.GiftPack{
		Id: req.Id, Name: req.Name, GameId: req.GameId, Description: req.Description,
		Timezone: req.Timezone, StartAt: req.StartAt, EndAt: req.EndAt,
		Channel: req.Channel, PerUserLimit: req.PerUserLimit, TotalLimit: req.TotalLimit, CodeRequired: req.CodeRequired,
	}
	if p.ServerIds, err = marshalInts(req.ServerIds); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid server_ids config")
	}
	if p.Audience, err = marshalJSON(req.Audience); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid audience config")
	}
	if p.Content, err = marshalJSON(req.Content); err != nil {
		return nil, newAPIError(http.StatusBadRequest, "invalid gift pack content")
	}
	if err := l.svcCtx.GiftPackDB.Update(p); err != nil {
		l.Errorf("update gift pack %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update gift pack")
	}
	l.packAudit(req.Id, userID, role, "gift_pack_update", ip, map[string]any{"name": p.Name})
	got, _ := l.svcCtx.GiftPackDB.Get(req.Id)
	return &types.GiftPackResponse{GiftPack: toPackView(got)}, nil
}

func (l *GiftPackLogic) Publish(req *types.GiftPackPathRequest, authHeader string) (*types.GiftPackResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := l.requireStatus(req.Id, model.GiftPackStatusDraft); err != nil {
		return nil, err
	}
	// Code packs must have available codes before publishing (otherwise they
	// sell out on publish, which is pointless).
	if err := l.ensureStock(req.Id); err != nil {
		return nil, err
	}
	if err := l.svcCtx.GiftPackDB.SetStatus(req.Id, model.GiftPackStatusPublished); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to publish gift pack")
	}
	l.packAudit(req.Id, userID, role, "gift_pack_publish", ip, nil)
	got, _ := l.svcCtx.GiftPackDB.Get(req.Id)
	return &types.GiftPackResponse{GiftPack: toPackView(got)}, nil
}

func (l *GiftPackLogic) Disable(req *types.GiftPackPathRequest, authHeader string) (*types.GiftPackResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	if err := l.requireStatus(req.Id, model.GiftPackStatusPublished); err != nil {
		return nil, err
	}
	if err := l.svcCtx.GiftPackDB.SetStatus(req.Id, model.GiftPackStatusDisabled); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to disable gift pack")
	}
	l.packAudit(req.Id, userID, role, "gift_pack_disable", ip, nil)
	got, _ := l.svcCtx.GiftPackDB.Get(req.Id)
	return &types.GiftPackResponse{GiftPack: toPackView(got)}, nil
}

func (l *GiftPackLogic) Revise(req *types.GiftPackPathRequest, authHeader string) (*types.GiftPackResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	p, err := l.svcCtx.GiftPackDB.Get(req.Id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.Status == model.GiftPackStatusDraft {
		return nil, newAPIError(http.StatusConflict, "already a draft")
	}
	if err := l.svcCtx.GiftPackDB.SetStatus(req.Id, model.GiftPackStatusDraft); err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to revise to draft")
	}
	l.packAudit(req.Id, userID, role, "gift_pack_revise", ip, map[string]any{"from": p.Status})
	got, _ := l.svcCtx.GiftPackDB.Get(req.Id)
	return &types.GiftPackResponse{GiftPack: toPackView(got)}, nil
}

func (l *GiftPackLogic) List(req *types.GiftPackListRequest, authHeader string) (*types.GiftPackListResponse, error) {
	if _, err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.GiftPackDB.List(req.GameId, req.Status, 100)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	items := make([]types.GiftPackView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toPackView(r))
	}
	return &types.GiftPackListResponse{Items: items}, nil
}

func (l *GiftPackLogic) Get(req *types.GiftPackPathRequest, authHeader string) (*types.GiftPackResponse, error) {
	if _, err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	p, err := l.svcCtx.GiftPackDB.Get(req.Id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	return &types.GiftPackResponse{GiftPack: toPackView(p)}, nil
}

// ImportCodes bulk-imports code stock (admin surface; codes can be added
// while draft/published, not while disabled).
func (l *GiftPackLogic) ImportCodes(req *types.ImportCodesRequest, authHeader string) (*types.ImportCodesResponse, error) {
	userID, ip := actor(l.ctx)
	role, err := requireAdminRole(l.ctx, l.svcCtx, authHeader)
	if err != nil {
		return nil, err
	}
	p, err := l.svcCtx.GiftPackDB.Get(req.Id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.Status == model.GiftPackStatusDisabled {
		return nil, newAPIError(http.StatusConflict, "codes cannot be imported into a disabled gift pack")
	}
	if len(req.Codes) == 0 {
		return nil, newAPIError(http.StatusBadRequest, "codes list is required")
	}
	imported, dup, err := l.svcCtx.GiftPackDB.ImportCodes(req.Id, req.Codes)
	if err != nil {
		l.Errorf("import codes pack=%d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to import codes")
	}
	l.packAudit(req.Id, userID, role, "gift_pack_import_codes", ip,
		map[string]any{"imported": imported, "duplicate": dup})
	return &types.ImportCodesResponse{Imported: imported, Duplicate: dup}, nil
}

func (l *GiftPackLogic) ListCodes(req *types.CodeListRequest, authHeader string) (*types.CodeListResponse, error) {
	if _, err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	if _, err := l.svcCtx.GiftPackDB.Get(req.Id); errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	rows, err := l.svcCtx.GiftPackDB.ListCodes(req.Id, req.Status, 500)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query codes")
	}
	codes := make([]types.CodeView, 0, len(rows))
	for _, c := range rows {
		codes = append(codes, toCodeView(c))
	}
	return &types.CodeListResponse{Codes: codes}, nil
}

func (l *GiftPackLogic) ListClaims(req *types.ClaimListAdminRequest, authHeader string) (*types.ClaimListResponse, error) {
	if _, err := requireAdminRole(l.ctx, l.svcCtx, authHeader); err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.GiftPackDB.ListClaims(req.PackId, req.AccountId, 100)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query claim records")
	}
	claims := make([]types.ClaimView, 0, len(rows))
	for _, c := range rows {
		claims = append(claims, toClaimView(c))
	}
	return &types.ClaimListResponse{Claims: claims}, nil
}

// PlayerList is the player-facing pack listing: published + window covering
// now + (optional) server match.
func (l *GiftPackLogic) PlayerList(gameID string, serverID int64, authHeader string) (*types.PlayerGiftPackListResponse, error) {
	if _, err := l.requirePlayer(authHeader); err != nil {
		return nil, err
	}
	now := l.now()
	rows, err := l.svcCtx.GiftPackDB.ListPublishedByGame(gameID, now)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	accountID := l.accountID()
	items := make([]types.PlayerGiftPackView, 0, len(rows))
	for _, p := range rows {
		if !packTargetHit(p, serverID) {
			continue
		}
		view := types.PlayerGiftPackView{GiftPackView: toPackView(p)}
		view.AvailableCodes, _ = l.svcCtx.GiftPackDB.CountAvailableCodes(p.Id)
		view.ClaimedCount, _ = l.svcCtx.GiftPackDB.CountClaims(p.Id, accountID)
		items = append(items, view)
	}
	return &types.PlayerGiftPackListResponse{Items: items}, nil
}

func (l *GiftPackLogic) PlayerGet(id int64, authHeader string) (*types.PlayerGiftPackView, error) {
	if _, err := l.requirePlayer(authHeader); err != nil {
		return nil, err
	}
	p, err := l.svcCtx.GiftPackDB.Get(id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.Status != model.GiftPackStatusPublished {
		return nil, newAPIError(http.StatusNotFound, "gift pack is not published")
	}
	view := types.PlayerGiftPackView{GiftPackView: toPackView(p)}
	view.AvailableCodes, _ = l.svcCtx.GiftPackDB.CountAvailableCodes(p.Id)
	view.ClaimedCount, _ = l.svcCtx.GiftPackDB.CountClaims(p.Id, l.accountID())
	return &view, nil
}

// Claim handles a player claim: per_user_limit enforcement + request_id
// idempotency + atomic code issuance for code packs.
func (l *GiftPackLogic) Claim(req *types.ClaimGiftPackRequest, authHeader string) (*types.ClaimGiftPackResponse, error) {
	accountID, err := l.requirePlayer(authHeader)
	if err != nil {
		return nil, err
	}
	req.RequestId = strings.TrimSpace(req.RequestId)
	if req.RequestId == "" {
		return nil, newAPIError(http.StatusBadRequest, "request_id idempotency key is required")
	}
	p, err := l.svcCtx.GiftPackDB.Get(req.Id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return nil, newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.Status != model.GiftPackStatusPublished {
		return nil, newAPIError(http.StatusConflict, "gift pack is not published or has been delisted")
	}
	now := l.now()
	if now < p.StartAt || now > p.EndAt {
		return nil, newAPIError(http.StatusConflict, "gift pack is outside its active period")
	}
	if !packTargetHit(p, req.ServerId) {
		return nil, newAPIError(http.StatusForbidden, "server is not within the gift pack's scope")
	}
	if err := packAudienceHit(p, req.AudienceType); err != nil {
		return nil, err
	}

	// Idempotency: resubmitting the same request key returns the existing
	// claim (no new record, no duplicate code).
	if existing, err := l.svcCtx.GiftPackDB.GetClaimByRequest(p.Id, accountID, req.RequestId); err == nil {
		resp := &types.ClaimGiftPackResponse{Claim: toClaimView(existing)}
		if existing.CodeId > 0 {
			if c, err := l.svcCtx.GiftPackDB.GetCode(existing.CodeId); err == nil {
				resp.Code = &types.CodeView{}
				*resp.Code = toCodeView(c)
			}
		}
		return resp, nil
	} else if !errors.Is(err, model.ErrGiftPackClaimNotFound) {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query claim records")
	}

	count, err := l.svcCtx.GiftPackDB.CountClaims(p.Id, accountID)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to check the claim limit")
	}
	if count >= p.PerUserLimit {
		return nil, newAPIError(http.StatusConflict, "claim limit reached")
	}

	claim := &model.GiftPackClaim{
		PackId: p.Id, AccountId: accountID, GameId: p.GameId,
		ServerId: req.ServerId, RoleId: req.RoleId,
		ClaimIndex: count + 1, RequestId: req.RequestId, Status: model.ClaimStatusClaimed,
	}
	// Total cap (stock budget): total_limit>0 uses a conditional INSERT for
	// an atomic check (direct-delivery packs cannot oversell under
	// concurrency); 0 = unlimited, plain insert.
	var insertErr error
	if p.TotalLimit > 0 {
		insertErr = l.svcCtx.GiftPackDB.InsertClaimCapped(claim, p.TotalLimit)
		if errors.Is(insertErr, model.ErrGiftPackClaimTotalReached) {
			return nil, newAPIError(http.StatusConflict, "gift pack is fully claimed")
		}
	} else {
		insertErr = l.svcCtx.GiftPackDB.InsertClaim(claim)
	}
	if insertErr != nil {
		// Unique conflict: request-key idempotency / slot-limit concurrency.
		if existing, e2 := l.svcCtx.GiftPackDB.GetClaimByRequest(p.Id, accountID, req.RequestId); e2 == nil {
			resp := &types.ClaimGiftPackResponse{Claim: toClaimView(existing)}
			if existing.CodeId > 0 {
				if c, e3 := l.svcCtx.GiftPackDB.GetCode(existing.CodeId); e3 == nil {
					resp.Code = &types.CodeView{}
					*resp.Code = toCodeView(c)
				}
			}
			return resp, nil
		}
		return nil, newAPIError(http.StatusConflict, "claim limit reached")
	}

	// Code packs: atomically issue one available code (concurrency-safe; if
	// none remain, release the claim record and report exhaustion).
	var code *model.GiftPackCode
	if p.CodeRequired {
		codeID, codeStr, err := l.svcCtx.GiftPackDB.IssueCode(p.Id, accountID, claim.Id, 0)
		if err != nil {
			if errors.Is(err, model.ErrGiftPackCodeNotFound) {
				_ = l.svcCtx.GiftPackDB.ReleaseClaim(claim.Id)
				return nil, newAPIError(http.StatusConflict, "gift pack codes are exhausted")
			}
			_ = l.svcCtx.GiftPackDB.ReleaseClaim(claim.Id)
			return nil, newAPIError(http.StatusInternalServerError, "failed to issue gift pack code")
		}
		if err := l.svcCtx.GiftPackDB.BindClaimCode(claim.Id, codeID); err != nil {
			l.Errorf("bind claim code claim=%d code=%d failed: %v", claim.Id, codeID, err)
		}
		// Re-read the issued code (includes bound account/claim/issued-at)
		// instead of hand-building a view that may miss fields.
		if got, err := l.svcCtx.GiftPackDB.GetCode(codeID); err == nil {
			code = got
		} else {
			code = &model.GiftPackCode{Id: codeID, PackId: p.Id, Code: codeStr,
				Status: model.CodeStatusIssued, AccountId: accountID, ClaimId: claim.Id}
		}
	}

	l.packAudit(p.Id, l.userID(), "player", "gift_pack_claim", "",
		map[string]any{"account_id": accountID, "claim_index": claim.ClaimIndex, "code_id": claim.CodeId})
	resp := &types.ClaimGiftPackResponse{Claim: toClaimView(claim)}
	if code != nil {
		resp.Code = &types.CodeView{}
		*resp.Code = toCodeView(code)
	}
	return resp, nil
}

// MyClaims lists the player's claim records.
func (l *GiftPackLogic) MyClaims(authHeader string) (*types.ClaimListResponse, error) {
	accountID, err := l.requirePlayer(authHeader)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.GiftPackDB.ListClaimsByAccount(accountID, 100)
	if err != nil {
		return nil, newAPIError(http.StatusInternalServerError, "failed to query claim records")
	}
	claims := make([]types.ClaimView, 0, len(rows))
	for _, c := range rows {
		claims = append(claims, toClaimView(c))
	}
	return &types.ClaimListResponse{Claims: claims}, nil
}

// Redeem is the game-server redemption callback (S2S signed): issued → used.
// Actual content delivery belongs to the game server / Courier cdk; this
// endpoint only records the redemption fact (idempotent: already-used counts
// as success). Signature verification precedes parsing; a missing secret is
// fail-closed (same as the GP-302 evaluate entry and the payments delivery
// seam).
func (l *GiftPackLogic) Redeem(rawBody []byte, signature string) error {
	secret := l.svcCtx.Config.Reward.Secret
	if strings.TrimSpace(secret) == "" {
		return newAPIError(http.StatusForbidden, "redemption secret not configured (fail-closed)")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(strings.ToLower(strings.TrimSpace(signature)))) {
		return newAPIError(http.StatusForbidden, "invalid redemption signature")
	}
	var req types.RedeemGiftPackRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return newAPIError(http.StatusBadRequest, "failed to parse redemption request")
	}
	if req.CodeId <= 0 {
		return newAPIError(http.StatusBadRequest, "code_id is required")
	}
	if _, err := l.svcCtx.GiftPackDB.GetCode(req.CodeId); errors.Is(err, model.ErrGiftPackCodeNotFound) {
		return newAPIError(http.StatusNotFound, "redemption code not found")
	}
	if err := l.svcCtx.GiftPackDB.MarkCodeUsed(req.CodeId); err != nil {
		if errors.Is(err, model.ErrGiftPackCodeNotFound) {
			return nil // already redeemed: idempotent success
		}
		return newAPIError(http.StatusInternalServerError, "failed to record redemption")
	}
	l.packAudit(req.PackId, 0, "internal", "gift_pack_redeem", "", map[string]any{"code_id": req.CodeId})
	return nil
}

// ---- helpers ----

func (l *GiftPackLogic) requireStatus(id int64, want string) error {
	p, err := l.svcCtx.GiftPackDB.Get(id)
	if errors.Is(err, model.ErrGiftPackNotFound) {
		return newAPIError(http.StatusNotFound, "gift pack not found")
	}
	if err != nil {
		return newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.Status != want {
		if want == model.GiftPackStatusDraft {
			return newAPIError(http.StatusConflict, "only drafts can be published (published ones must disable or revise first)")
		}
		return newAPIError(http.StatusConflict, "only published gift packs can be disabled")
	}
	return nil
}

func (l *GiftPackLogic) ensureStock(id int64) error {
	p, err := l.svcCtx.GiftPackDB.Get(id)
	if err != nil {
		return newAPIError(http.StatusInternalServerError, "failed to query gift pack")
	}
	if p.CodeRequired {
		n, err := l.svcCtx.GiftPackDB.CountAvailableCodes(id)
		if err != nil {
			return newAPIError(http.StatusInternalServerError, "failed to query code stock")
		}
		if n == 0 {
			return newAPIError(http.StatusBadRequest, "code packs require available codes imported before publishing")
		}
	}
	return nil
}

func (l *GiftPackLogic) requirePlayer(authHeader string) (string, error) {
	if authHeader == "" {
		// Player routes already pass AuthMiddleware; this is a fallback.
		return "", newAPIError(http.StatusUnauthorized, "missing authentication")
	}
	return l.accountID(), nil
}

func (l *GiftPackLogic) userID() int64 {
	v, _ := l.ctx.Value("user_id").(int64)
	return v
}

func (l *GiftPackLogic) accountID() string {
	return strconv.FormatInt(l.userID(), 10)
}

func (l *GiftPackLogic) now() string {
	return nowStr()
}

// nowStr returns the current UTC time (RFC3339, the same format as the time
// strings stored in model tables).
func nowStr() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (l *GiftPackLogic) packAudit(packID, actorID int64, role, action, ip string, detail any) {
	var detailJSON string
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			detailJSON = string(b)
		}
	}
	_ = l.svcCtx.ActivityDB.LogAudit(&model.ActivityAuditLog{
		ActivityId: packID, ActorId: actorID, ActorRole: role,
		Action: action, Detail: detailJSON, Ip: ip,
	})
}

// packTargetHit checks the server match (empty server_ids = all servers).
func packTargetHit(p *model.GiftPack, serverID int64) bool {
	if strings.TrimSpace(p.ServerIds) == "" {
		return true
	}
	var ids []int64
	if err := json.Unmarshal([]byte(p.ServerIds), &ids); err != nil {
		return false
	}
	if len(ids) == 0 {
		return true
	}
	for _, id := range ids {
		if id == serverID {
			return true
		}
	}
	return false
}

// packAudienceHit checks the audience match (audience.type empty or "all"
// passes; targeted packs require an equal audience tag on the request — a
// missing one does not hit, fail-closed).
func packAudienceHit(p *model.GiftPack, playerSegment string) error {
	var aud map[string]any
	if err := json.Unmarshal([]byte(p.Audience), &aud); err != nil || len(aud) == 0 {
		return nil
	}
	t, _ := aud["type"].(string)
	if t == "" || t == "all" {
		return nil
	}
	if t != strings.TrimSpace(playerSegment) {
		return newAPIError(http.StatusForbidden, "audience mismatch")
	}
	return nil
}

func toPackView(p *model.GiftPack) types.GiftPackView {
	return types.GiftPackView{
		Id: p.Id, Name: p.Name, GameId: p.GameId, Description: p.Description,
		Status: p.Status, Timezone: p.Timezone, StartAt: p.StartAt, EndAt: p.EndAt,
		ServerIds: unmarshalInts(p.ServerIds), Channel: p.Channel,
		Audience: unmarshalJSON(p.Audience), PerUserLimit: p.PerUserLimit,
		TotalLimit: p.TotalLimit, CodeRequired: p.CodeRequired, Content: unmarshalJSON(p.Content),
		CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func toCodeView(c *model.GiftPackCode) types.CodeView {
	return types.CodeView{
		Id: c.Id, PackId: c.PackId, Code: c.Code, Status: c.Status,
		AccountId: c.AccountId, ClaimId: c.ClaimId, IssuedAt: c.IssuedAt,
		UsedAt: c.UsedAt, CreatedAt: c.CreatedAt,
	}
}

func toClaimView(c *model.GiftPackClaim) types.ClaimView {
	return types.ClaimView{
		Id: c.Id, PackId: c.PackId, AccountId: c.AccountId, GameId: c.GameId,
		ServerId: c.ServerId, RoleId: c.RoleId, ClaimIndex: c.ClaimIndex,
		RequestId: c.RequestId, Status: c.Status, CreatedAt: c.CreatedAt,
	}
}
