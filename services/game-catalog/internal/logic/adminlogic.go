package logic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/game-catalog/internal/notify"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// AdminLogic admin console logic (GP-103): roles/partners/ownership/review/publish/versions/audit.
// Every mutating operation writes an audit log; audit failure is only logged and never blocks the main operation.
type AdminLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminLogic {
	return &AdminLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// audit records an operation audit; failures are only logged (audit writes must not drag down the main operation).
func (l *AdminLogic) audit(action, resourceType, resourceID, before, after string) {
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

func toJSON(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func (l *AdminLogic) GrantRole(req *types.GrantRoleRequest) (*types.GrantRoleResponse, error) {
	if req.UserId <= 0 {
		return nil, newAPIError(http.StatusBadRequest, "invalid user id")
	}
	if req.Role == model.RolePartner && req.PartnerId > 0 {
		// partner role requires binding to an existing partner entity
		if _, err := l.svcCtx.AdminRepository.GetPartner(req.PartnerId); err != nil {
			if errors.Is(err, model.ErrPartnerNotFound) {
				return nil, newAPIError(http.StatusNotFound, "partner not found")
			}
			return nil, newAPIError(http.StatusInternalServerError, "failed to query partner")
		}
	}
	if err := l.svcCtx.AdminRepository.SetRole(req.UserId, req.Role, req.PartnerId); err != nil {
		l.Errorf("grant role failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to write role")
	}
	l.audit("role_grant", "role", "", "", toJSON(req))
	return &types.GrantRoleResponse{UserId: req.UserId, Role: req.Role, PartnerId: req.PartnerId}, nil
}

func (l *AdminLogic) CreatePartner(req *types.CreatePartnerRequest) (*types.Partner, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, newAPIError(http.StatusBadRequest, "partner name must not be empty")
	}
	p, err := l.svcCtx.AdminRepository.CreatePartner(req.Name, req.ContactEmail)
	if err != nil {
		l.Errorf("create partner failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to create partner")
	}
	l.audit("partner_create", "partner", "", "", toJSON(toPartner(p)))
	return toPartner(p), nil
}

func (l *AdminLogic) ListPartners() (*types.PartnerListResponse, error) {
	partners, err := l.svcCtx.AdminRepository.ListPartners()
	if err != nil {
		l.Errorf("list partners failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query partner")
	}
	out := make([]types.Partner, 0, len(partners))
	for _, p := range partners {
		out = append(out, *toPartner(p))
	}
	return &types.PartnerListResponse{Partners: out}, nil
}

func (l *AdminLogic) SetPartnerStatus(req *types.SetPartnerStatusRequest) (*types.Partner, error) {
	before, err := l.svcCtx.AdminRepository.GetPartner(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrPartnerNotFound) {
			return nil, newAPIError(http.StatusNotFound, "partner not found")
		}
		l.Errorf("get partner failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query partner")
	}
	p, err := l.svcCtx.AdminRepository.SetPartnerStatus(req.Id, req.Status)
	if err != nil {
		l.Errorf("set partner status failed: %v", err)
		return nil, newAPIError(http.StatusBadRequest, err.Error())
	}
	l.audit("partner_status", "partner", "", toJSON(toPartner(before)), toJSON(toPartner(p)))
	return toPartner(p), nil
}

// GetOwnershipInternal verifies item merchant ownership across services (payments item config):
// reads the authoritative ownership record from game-catalog; missing/revoked always returns an error so the caller can fail closed.
func (l *AdminLogic) GetOwnershipInternal(gameID string) (*types.GameOwnership, error) {
	o, err := l.svcCtx.AdminRepository.GetOwnership(gameID)
	if err != nil {
		if errors.Is(err, model.ErrOwnershipMissing) {
			return nil, newAPIError(http.StatusNotFound, "game ownership not found")
		}
		l.Errorf("get ownership failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query game ownership")
	}
	return toOwnership(o), nil
}

func (l *AdminLogic) AssignOwnership(req *types.AssignOwnershipRequest) (*types.GameOwnership, error) {
	if _, err := l.svcCtx.GameRepository.Get(req.Id); err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query game")
	}
	if _, err := l.svcCtx.AdminRepository.GetPartner(req.PartnerId); err != nil {
		if errors.Is(err, model.ErrPartnerNotFound) {
			return nil, newAPIError(http.StatusNotFound, "partner not found")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query partner")
	}
	actorID, _ := l.ctx.Value("user_id").(int64)
	before, _ := l.svcCtx.AdminRepository.GetOwnership(req.Id)
	o, err := l.svcCtx.AdminRepository.AssignOwnership(req.Id, req.PartnerId, actorID)
	if err != nil {
		l.Errorf("assign ownership failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to write game ownership")
	}
	l.audit("ownership_assign", "game", req.Id, toJSON(toOwnership(before)), toJSON(toOwnership(o)))
	return toOwnership(o), nil
}

func (l *AdminLogic) ListReviews(req *types.ListReviewsRequest) (*types.ReviewsListResponse, error) {
	limit, offset := clampPage(req.Limit, req.Offset, 100)
	reviews, total, err := l.svcCtx.AdminRepository.ListReviews(strings.TrimSpace(req.Status), limit, offset)
	if err != nil {
		l.Errorf("list reviews failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query review queue")
	}
	out := make([]types.GameReview, 0, len(reviews))
	for _, r := range reviews {
		out = append(out, *toReview(r))
	}
	return &types.ReviewsListResponse{Reviews: out, Total: total}, nil
}

func (l *AdminLogic) DecideReview(req *types.DecideReviewRequest) (*types.GameReview, error) {
	if req.Decision != model.ReviewApprove && req.Decision != model.ReviewReject {
		return nil, newAPIError(http.StatusBadRequest, "review decision must be approve/reject")
	}
	if req.Decision == model.ReviewReject && strings.TrimSpace(req.Reason) == "" {
		return nil, newAPIError(http.StatusBadRequest, "a review reason is required for rejection")
	}
	review, err := l.svcCtx.AdminRepository.GetReview(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrReviewNotFound) {
			return nil, newAPIError(http.StatusNotFound, "submission not found")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query submission")
	}
	actorID, _ := l.ctx.Value("user_id").(int64)
	review, err = l.svcCtx.AdminRepository.DecideReview(req.Id, actorID, req.Decision, req.Reason)
	if err != nil {
		if strings.Contains(err.Error(), "already decided") {
			return nil, newAPIError(http.StatusConflict, "submission already decided")
		}
		l.Errorf("decide review failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update review")
	}

	// Sync resource status: profile submissions (empty version_id) update game status; version submissions update version status.
	var statusErr error
	if review.VersionId == "" {
		if req.Decision == model.ReviewApprove {
			// GP-401 launch notification: approval-driven listing is also a listing transition, so fetch the old status first for transition detection
			beforeGame, gerr := l.svcCtx.GameRepository.Get(review.GameId)
			if gerr != nil {
				l.Errorf("query game before approve failed: %v", gerr)
				return nil, newAPIError(http.StatusInternalServerError, "failed to query game")
			}
			afterGame, serr := l.svcCtx.GameRepository.SetStatus(review.GameId, model.GameStatusApproved, "")
			if serr != nil {
				statusErr = serr
			} else {
				l.notifyGameLaunch(beforeGame, afterGame)
			}
		} else {
			_, statusErr = l.svcCtx.GameRepository.SetStatus(review.GameId, model.GameStatusRejected, req.Reason)
		}
	} else {
		if req.Decision == model.ReviewApprove {
			_, statusErr = l.svcCtx.AdminRepository.SetVersionStatus(review.VersionId, model.VersionStatusApproved, "")
		} else {
			_, statusErr = l.svcCtx.AdminRepository.SetVersionStatus(review.VersionId, model.VersionStatusRejected, req.Reason)
		}
	}
	if statusErr != nil {
		l.Errorf("sync resource status after review failed: %v", statusErr)
		return nil, newAPIError(http.StatusInternalServerError, "failed to sync resource status")
	}

	l.audit("review_"+req.Decision, "game", review.GameId, toJSON(toReview(review)), "")
	return toReview(review), nil
}

func (l *AdminLogic) setGameStatus(gameID, status, action, reason string) (*types.Game, error) {
	before, err := l.svcCtx.GameRepository.Get(gameID)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query game")
	}
	after, err := l.svcCtx.GameRepository.SetStatus(gameID, status, reason)
	if err != nil {
		l.Errorf("%s failed: %v", action, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to update game status")
	}
	l.audit(action, "game", gameID, toJSON(toTypesGame(before)), toJSON(toTypesGame(after)))
	// GP-401 launch notification (F05): not-listed → listed transition fans out game_launch to the favoriting audience
	l.notifyGameLaunch(before, after)
	g := toTypesGame(after)
	return &g, nil
}

// notifyGameLaunch GP-401 launch notification (F05): when a game becomes listed and was not listed before,
// fans out game_launch to users who favorited it (in-app notification + realtime-hub remote push).
// Skipped when community is not configured; failures are only logged and do not affect the listing result.
func (l *AdminLogic) notifyGameLaunch(before, after *model.Game) {
	if before == nil || after == nil {
		return
	}
	if before.Status == model.GameStatusApproved || after.Status != model.GameStatusApproved {
		return
	}
	if !l.svcCtx.Notify.Enabled() {
		return
	}
	users, err := l.svcCtx.AdminRepository.ListFavoriteUsersByGame(after.Id, 10000)
	if err != nil {
		l.Errorf("list favorite users for game %s failed: %v", after.Id, err)
		return
	}
	if len(users) == 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds: users, Type: "game_launch", TargetId: 0,
		Content: "您收藏的游戏《" + after.Title + "》已上线，快来体验", // i18n-keep
	})
}

func (l *AdminLogic) PublishGame(id string) (*types.Game, error) {
	return l.setGameStatus(id, model.GameStatusApproved, "game_publish", "")
}

func (l *AdminLogic) UnpublishGame(id string) (*types.Game, error) {
	return l.setGameStatus(id, model.GameStatusOffline, "game_unpublish", "")
}

func (l *AdminLogic) ListVersions(gameID string) (*types.VersionListResponse, error) {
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

// versionOfGame checks that the version exists and belongs to the given game, returning the version.
func (l *AdminLogic) versionOfGame(gameID, versionID string) (*model.GameVersion, error) {
	v, err := l.svcCtx.AdminRepository.GetVersion(versionID)
	if err != nil {
		if errors.Is(err, model.ErrVersionNotFound) {
			return nil, newAPIError(http.StatusNotFound, "version not found")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	if v.GameId != gameID {
		return nil, newAPIError(http.StatusBadRequest, "version does not belong to this game")
	}
	return v, nil
}

// PublishVersion publishes a channel package (GP-104): the model layer validates approval and that version numbers do not regress.
func (l *AdminLogic) PublishVersion(gameID, versionID string) (*types.GameVersion, error) {
	before, err := l.versionOfGame(gameID, versionID)
	if err != nil {
		return nil, err
	}
	v, err := l.svcCtx.AdminRepository.PublishVersion(versionID)
	if err != nil {
		if strings.Contains(err.Error(), "only approved versions can be published") {
			return nil, newAPIError(http.StatusBadRequest, err.Error())
		}
		if strings.Contains(err.Error(), "lower than the currently published version") {
			return nil, newAPIError(http.StatusConflict, err.Error())
		}
		l.Errorf("publish version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to publish version")
	}
	l.audit("version_publish", "version", versionID, toJSON(toVersion(before)), toJSON(toVersion(v)))
	// GP-306 version notification: fans out a new-version notification to the game's reservation audience (community persistence +
	// realtime-hub remote push); notification failure is only logged and does not affect the publish result.
	l.notifyGameVersion(gameID, v)
	return toVersion(v), nil
}

// notifyGameVersion GP-306 version notification: the audience is users who reserved any server of the game.
// Skipped when community is not configured (Enabled=false avoids a pointless audience query).
func (l *AdminLogic) notifyGameVersion(gameID string, v *model.GameVersion) {
	if !l.svcCtx.Notify.Enabled() {
		return
	}
	users, err := l.svcCtx.AdminRepository.ListReservationUsersByGame(gameID, 10000)
	if err != nil {
		l.Errorf("list reservation users for game %s failed: %v", gameID, err)
		return
	}
	if len(users) == 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds: users, Type: "game_version", TargetId: 0,
		Content: "您预约的游戏发布了新版本 " + v.Version + "，欢迎更新体验", // i18n-keep
	})
}

// RevokeVersion revokes a channel package (GP-104).
func (l *AdminLogic) RevokeVersion(gameID, versionID string) (*types.GameVersion, error) {
	before, err := l.versionOfGame(gameID, versionID)
	if err != nil {
		return nil, err
	}
	v, err := l.svcCtx.AdminRepository.RevokeVersion(versionID)
	if err != nil {
		if strings.Contains(err.Error(), "only published versions can be revoked") {
			return nil, newAPIError(http.StatusBadRequest, err.Error())
		}
		l.Errorf("revoke version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to revoke version")
	}
	l.audit("version_revoke", "version", versionID, toJSON(toVersion(before)), toJSON(toVersion(v)))
	return toVersion(v), nil
}

func (l *AdminLogic) ListAuditLogs(req *types.ListAuditRequest) (*types.AuditListResponse, error) {
	limit, offset := clampPage(req.Limit, req.Offset, 200)
	logs, total, err := l.svcCtx.AdminRepository.ListAuditLogs(strings.TrimSpace(req.ResourceType), limit, offset)
	if err != nil {
		l.Errorf("list audit failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query audit logs")
	}
	out := make([]types.AuditLog, 0, len(logs))
	for _, log := range logs {
		out = append(out, *toAudit(log))
	}
	return &types.AuditListResponse{Logs: out, Total: total}, nil
}

// Me returns the platform role of the current logged-in account (for navigation/entry permissions).
// The role prefers the value written into the context by middleware; the owning partner is queried directly (0 for non-partner roles).
func (l *AdminLogic) Me() (*types.MeResponse, error) {
	userID, _ := l.ctx.Value("user_id").(int64)
	username, _ := l.ctx.Value("username").(string)
	role, _ := l.ctx.Value("role").(string)
	dbRole, partnerID, err := l.svcCtx.AdminRepository.GetRoleWithPartner(userID)
	if err != nil {
		l.Errorf("get role failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query role")
	}
	if role == "" {
		role = dbRole
	}
	return &types.MeResponse{UserId: userID, Username: username, Role: role, PartnerId: partnerID}, nil
}

func clampPage(limit, offset, maxLimit int64) (int, int) {
	if limit <= 0 {
		limit = 20
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return int(limit), int(offset)
}
