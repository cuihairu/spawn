package logic

import (
	"context"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateGameTagsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateGameTagsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateGameTagsLogic {
	return &UpdateGameTagsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// UpdateGameTags replaces the game's tags wholesale (full replacement, idempotent). Tags are display info used only for filtering/badges;
// they do not enable payment or download capabilities (capabilities are controlled by the courier_game_mapping config table, see the M0 integration design).
func (l *UpdateGameTagsLogic) UpdateGameTags(req *types.UpdateGameTagsRequest) (*types.GameDetailResponse, error) {
	if len(req.Tags) > 20 {
		return nil, newAPIError(http.StatusBadRequest, "tag count must not exceed 20")
	}
	for _, tag := range req.Tags {
		if len([]rune(tag)) > 32 {
			return nil, newAPIError(http.StatusBadRequest, "a single tag must not exceed 32 characters")
		}
	}

	game, err := l.svcCtx.GameRepository.SetTags(req.Id, req.Tags)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("update game tags failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "update failed")
	}
	// GP-004: tag maintenance is an ops action, write an audit (failure only logged, does not block the return).
	l.audit("game_tag_update", "game", req.Id, "", toJSON(toTypesGame(game)))

	return &types.GameDetailResponse{
		Game: toTypesGame(game),
	}, nil
}

// audit writes the operation audit; failure only logged (writing the audit must not drag down the main operation).
// Skipped when AdminRepository is nil (not wired in unit tests).
func (l *UpdateGameTagsLogic) audit(action, resourceType, resourceID, before, after string) {
	if l.svcCtx.AdminRepository == nil {
		return
	}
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
