package logic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tappi/tappi/services/game-catalog/internal/notify"
	"github.com/tappi/tappi/services/game-catalog/internal/store"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// PartnerLogic partner self-service logic (GP-103 developer self-service entry):
// only games owned by the caller's own partner are visible/operable; profile and version submissions share one review flow.
type PartnerLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPartnerLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PartnerLogic {
	return &PartnerLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// partnerID returns the partner id bound to the current account; 0 when the role is not partner or no binding exists.
func (l *PartnerLogic) partnerID() int64 {
	userID, _ := l.ctx.Value("user_id").(int64)
	_, partnerID, err := l.svcCtx.AdminRepository.GetRoleWithPartner(userID)
	if err != nil {
		l.Errorf("query role binding failed: %v", err)
		return 0
	}
	return partnerID
}

// ownGame verifies the game belongs to the current partner (active), else 403/404.
func (l *PartnerLogic) ownGame(partnerID int64, gameID string) error {
	ownership, err := l.svcCtx.AdminRepository.GetOwnership(gameID)
	if err != nil {
		if errors.Is(err, model.ErrOwnershipMissing) {
			return newAPIError(http.StatusNotFound, "game not found")
		}
		return newAPIError(http.StatusInternalServerError, "failed to query game ownership")
	}
	if ownership.PartnerId != partnerID || ownership.Status != model.OwnershipActive {
		return newAPIError(http.StatusForbidden, "this game does not belong to the current partner")
	}
	return nil
}

// ListPartnerGames lists this partner's games (all statuses included: pending review and rejected stay visible).
func (l *PartnerLogic) ListPartnerGames() (*types.ListGamesResponse, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	gameIDs, err := l.svcCtx.AdminRepository.ListGamesByPartner(partnerID)
	if err != nil {
		l.Errorf("list partner games failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query partner games")
	}
	games := make([]types.Game, 0, len(gameIDs))
	for _, id := range gameIDs {
		g, err := l.svcCtx.GameRepository.Get(id)
		if err != nil {
			continue // leftover ownership row (game physically deleted): skip without blocking
		}
		games = append(games, toTypesGame(g))
	}
	return &types.ListGamesResponse{Games: games, Total: len(games)}, nil
}

// Submit submits a game profile or version for review: sets pending and records the review entry; duplicate submission is rejected while a pending review exists for the same resource.
func (l *PartnerLogic) Submit(req *types.PartnerSubmitRequest) (*types.GameReview, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if strings.TrimSpace(req.Id) == "" {
		return nil, newAPIError(http.StatusBadRequest, "game id must not be empty")
	}
	if err := l.ownGame(partnerID, req.Id); err != nil {
		return nil, err
	}
	userID, _ := l.ctx.Value("user_id").(int64)

	// version submission: verify the version exists and belongs to this game
	if req.VersionId != "" {
		v, err := l.svcCtx.AdminRepository.GetVersion(req.VersionId)
		if err != nil {
			if errors.Is(err, model.ErrVersionNotFound) {
				return nil, newAPIError(http.StatusNotFound, "version not found")
			}
			return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
		}
		if v.GameId != req.Id {
			return nil, newAPIError(http.StatusBadRequest, "version does not belong to this game")
		}
	}

	// duplicate-submission guard: reject when a pending record exists for the same resource
	pending, total, err := l.svcCtx.AdminRepository.ListReviews(model.ReviewPending, 1000, 0)
	if err != nil {
		l.Errorf("list pending reviews failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query review queue failed")
	}
	_ = total
	for _, r := range pending {
		if r.GameId == req.Id && r.VersionId == req.VersionId {
			return nil, newAPIError(http.StatusConflict, "this resource already has a pending review")
		}
	}

	review, err := l.svcCtx.AdminRepository.SubmitReview(req.Id, req.VersionId, userID)
	if err != nil {
		l.Errorf("submit review failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to submit review")
	}
	if req.VersionId == "" {
		if _, err := l.svcCtx.GameRepository.SetStatus(req.Id, model.GameStatusPending, ""); err != nil {
			l.Errorf("set game pending failed: %v", err)
			return nil, newAPIError(http.StatusInternalServerError, "failed to update game status")
		}
	} else if _, err := l.svcCtx.AdminRepository.SetVersionStatus(req.VersionId, model.VersionStatusPending, ""); err != nil {
		l.Errorf("set version pending failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update version status")
	}

	l.audit("submit_review", "game", req.Id, "", toJSON(toReview(review)))
	return toReview(review), nil
}

// audit writes the operation audit (partner actions are audited too).
func (l *PartnerLogic) audit(action, resourceType, resourceID, before, after string) {
	actorID, _ := l.ctx.Value("user_id").(int64)
	role, _ := l.ctx.Value("role").(string)
	ip, _ := l.ctx.Value("client_ip").(string)
	if err := l.svcCtx.AdminRepository.WriteAudit(&model.AuditLog{
		ActorId: actorID, ActorRole: role, Action: action,
		ResourceType: resourceType, ResourceId: resourceID,
		BeforeJson: before, AfterJson: after, Ip: ip,
	}); err != nil {
		l.Errorf("write audit failed: %v", err)
	}
}

// CreateVersion lets the partner create a version for its own game (draft, submitted for review afterwards).
func (l *PartnerLogic) CreateVersion(req *types.CreateVersionRequest) (*types.GameVersion, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if strings.TrimSpace(req.Version) == "" {
		return nil, newAPIError(http.StatusBadRequest, "version number must not be empty")
	}
	if err := l.ownGame(partnerID, req.Id); err != nil {
		return nil, err
	}
	v, err := l.svcCtx.AdminRepository.CreateVersion(&model.GameVersion{
		GameId:          req.Id,
		Version:         req.Version,
		Changelog:       req.Changelog,
		PackageName:     req.PackageName,
		VersionCode:     req.VersionCode,
		SignFingerprint: req.SignFingerprint,
		SizeBytes:       req.SizeBytes,
		Hash:            req.Hash,
		StorageUrl:      req.StorageUrl,
	})
	if err != nil {
		l.Errorf("create version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create version")
	}
	l.audit("version_create", "version", v.Id, "", toJSON(toVersion(v)))
	return toVersion(v), nil
}

// UploadPackage lets the partner upload a platform-hosted package for its own game version (GP-105, multipart).
// The body streams to disk without being held in memory; size/hash come from server-side measurement and override client-reported values.
// Only draft/pending/rejected allow a package swap (the model layer re-checks in UpdateVersionPackage to
// guard the race against concurrent moderation; the pre-check avoids writing the file for nothing); swapping is forbidden once moderated/published.
func (l *PartnerLogic) UploadPackage(gameId, versionId, fileName string, r io.Reader) (*types.GameVersion, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if err := l.ownGame(partnerID, gameId); err != nil {
		return nil, err
	}
	if l.svcCtx.PackageStore == nil {
		return nil, newAPIError(http.StatusInternalServerError, "package storage not configured")
	}
	v, err := l.svcCtx.AdminRepository.GetVersion(versionId)
	if errors.Is(err, model.ErrVersionNotFound) || (err == nil && v.GameId != gameId) {
		return nil, newAPIError(http.StatusNotFound, "version not found")
	}
	if err != nil {
		l.Errorf("get version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	switch v.Status {
	case model.VersionStatusDraft, model.VersionStatusPending, model.VersionStatusRejected:
	default:
		return nil, newAPIError(http.StatusConflict, "package replacement not allowed in the current version status")
	}
	size, hash, ext, err := l.svcCtx.PackageStore.Save(versionId, fileName, r)
	if errors.Is(err, store.ErrPackageTooLarge) {
		return nil, newAPIError(http.StatusRequestEntityTooLarge, "package exceeds the size limit")
	}
	if err != nil {
		l.Errorf("save package failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "save package failed")
	}
	storageUrl := store.PackageURLScheme + versionId + ext
	updated, err := l.svcCtx.AdminRepository.UpdateVersionPackage(versionId, "sha256:"+hash, size, storageUrl)
	if errors.Is(err, model.ErrVersionPackageLocked) {
		return nil, newAPIError(http.StatusConflict, "package replacement not allowed in the current version status")
	}
	if err != nil {
		l.Errorf("update version package failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "update version failed")
	}
	l.audit("version_package_upload", "version", versionId, toJSON(toVersion(v)), toJSON(toVersion(updated)))
	return toVersion(updated), nil
}

// ListVersions lists the versions of an owned game.
func (l *PartnerLogic) ListVersions(gameID string) (*types.VersionListResponse, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if err := l.ownGame(partnerID, gameID); err != nil {
		return nil, err
	}
	versions, err := l.svcCtx.AdminRepository.ListVersionsByGame(gameID)
	if err != nil {
		l.Errorf("list versions failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	out := make([]types.GameVersion, 0, len(versions))
	for _, v := range versions {
		out = append(out, *toVersion(v))
	}
	return &types.VersionListResponse{Versions: out}, nil
}

// ---- GP-201 game server catalog / recharge targets ----

func validServerStatus(status string) bool {
	switch status {
	case model.ServerStatusOpen, model.ServerStatusMaintenance, model.ServerStatusClosed:
		return true
	}
	return false
}

// CreateServer lets the partner create a game server (recharge target) for its own game.
func (l *PartnerLogic) CreateServer(req *types.CreateServerRequest) (*types.GameServer, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, newAPIError(http.StatusBadRequest, "server name must not be empty")
	}
	if req.Status != "" && !validServerStatus(req.Status) {
		return nil, newAPIError(http.StatusBadRequest, "invalid server status")
	}
	if err := l.ownGame(partnerID, req.Id); err != nil {
		return nil, err
	}
	s, err := l.svcCtx.AdminRepository.CreateGameServer(req.Id, &model.GameServer{
		Name: strings.TrimSpace(req.Name), Region: req.Region, Status: req.Status, Sort: req.Sort,
		PlannedOpenAt: req.PlannedOpenAt,
	})
	if err != nil {
		l.Errorf("create game server failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "create game server failed")
	}
	l.audit("game_server_create", "game_server", strconvFormatInt(s.Id), "", toJSON(toTypesServer(s)))
	return toTypesServer(s), nil
}

// UpdateServer updates a game server (rename/migration/status change); empty fields keep their current value.
func (l *PartnerLogic) UpdateServer(req *types.UpdateServerRequest) (*types.GameServer, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if err := l.ownGame(partnerID, req.Id); err != nil {
		return nil, err
	}
	current, err := l.svcCtx.AdminRepository.GetGameServer(req.ServerId)
	if errors.Is(err, model.ErrServerNotFound) || (err == nil && current.GameId != req.Id) {
		return nil, newAPIError(http.StatusNotFound, "server not found")
	}
	if err != nil {
		l.Errorf("get game server failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query servers")
	}
	beforeStatus := current.Status
	if req.Status != "" {
		if !validServerStatus(req.Status) {
			return nil, newAPIError(http.StatusBadRequest, "invalid server status")
		}
		current.Status = req.Status
	}
	if strings.TrimSpace(req.Name) != "" {
		current.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Region) != "" {
		current.Region = req.Region
	}
	if req.Sort > 0 {
		current.Sort = req.Sort
	}
	if strings.TrimSpace(req.PlannedOpenAt) != "" {
		current.PlannedOpenAt = strings.TrimSpace(req.PlannedOpenAt)
	}
	updated, err := l.svcCtx.AdminRepository.UpdateGameServer(current)
	if errors.Is(err, model.ErrServerNotFound) {
		return nil, newAPIError(http.StatusNotFound, "server not found")
	}
	if err != nil {
		l.Errorf("update game server failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "update game server failed")
	}
	// GP-306 server-open reminder: the non-open → open transition notifies the reservation audience (sent once,
	// notified_at is set); notification failure is only logged and does not affect the status change itself.
	if beforeStatus != model.ServerStatusOpen && updated.Status == model.ServerStatusOpen {
		NotifyServerOpen(l, l.svcCtx, updated)
	}
	l.audit("game_server_update", "game_server", strconvFormatInt(updated.Id), toJSON(toTypesServer(current)), toJSON(toTypesServer(updated)))
	return toTypesServer(updated), nil
}

// NotifyServerOpen GP-306 server-open reminder: fetch this server's unnotified reservations → fan out via community
// (in-app messages + realtime-hub remote push) → mark as notified. Skipped when community is not configured.
// Shared by both server-open paths: manual PATCH and the due-time scheduled scan (notified_at guarantees send-once).
func NotifyServerOpen(l logx.Logger, svcCtx *svc.ServiceContext, s *model.GameServer) {
	if !svcCtx.Notify.Enabled() {
		return
	}
	reservations, err := svcCtx.AdminRepository.ListUnnotifiedReservations(s.Id)
	if err != nil {
		l.Errorf("list reservations for server %d failed: %v", s.Id, err)
		return
	}
	if len(reservations) == 0 {
		return
	}
	ids := make([]int64, 0, len(reservations))
	for _, r := range reservations {
		ids = append(ids, r.UserId)
	}
	svcCtx.Notify.Publish(notify.Notification{
		UserIds: ids, Type: "server_open", TargetId: s.Id,
		Content: "您预约的区服「" + s.Name + "」已开服，欢迎进入游戏", // i18n-keep
	})
	if err := svcCtx.AdminRepository.MarkReservationsNotified(s.Id); err != nil {
		l.Errorf("mark reservations notified server %d failed: %v", s.Id, err)
	}
}

// AuditServerAutoOpen records the due-time auto-open audit (no operator: actor=0 / role=system,
// distinct from the manual PATCH game_server_update, so scheduled opens are traceable).
func AuditServerAutoOpen(l logx.Logger, svcCtx *svc.ServiceContext, serverID int64) {
	before := toJSON(map[string]any{"status": model.ServerStatusClosed})
	after := toJSON(map[string]any{"status": model.ServerStatusOpen})
	if err := svcCtx.AdminRepository.WriteAudit(&model.AuditLog{
		ActorId: 0, ActorRole: "system", Action: "game_server_auto_open",
		ResourceType: "game_server", ResourceId: strconvFormatInt(serverID),
		BeforeJson: before, AfterJson: after,
	}); err != nil {
		l.Errorf("write audit failed: %v", err)
	}
}

// ListPartnerServers game server list from the partner's view: all statuses visible (closed kept for reconciliation).
func (l *PartnerLogic) ListPartnerServers(gameID string) (*types.ServerListResponse, error) {
	partnerID := l.partnerID()
	if partnerID <= 0 {
		return nil, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if err := l.ownGame(partnerID, gameID); err != nil {
		return nil, err
	}
	servers, err := l.svcCtx.AdminRepository.ListGameServers(gameID, true)
	if err != nil {
		l.Errorf("list game servers failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query servers")
	}
	items := make([]types.GameServer, 0, len(servers))
	for _, s := range servers {
		items = append(items, *toTypesServer(s))
	}
	return &types.ServerListResponse{Items: items}, nil
}

func strconvFormatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}
