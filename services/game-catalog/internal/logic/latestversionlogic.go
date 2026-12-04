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

type LatestVersionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLatestVersionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LatestVersionLogic {
	return &LatestVersionLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Latest GP-105 public read of a game's currently published version metadata (controlled download entry):
// the client fetches latest first, then chooses "platform download (downloadable)" or "store link handoff (F08)".
// storage_url is an internal hosting detail and is always blanked in the public view.
func (l *LatestVersionLogic) Latest(gameId string) (*types.LatestVersionResponse, error) {
	if _, err := l.svcCtx.GameRepository.Get(gameId); err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("get game failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query game")
	}
	v, err := l.svcCtx.AdminRepository.GetLatestPublishedVersion(gameId)
	if errors.Is(err, model.ErrVersionNotFound) {
		return nil, newAPIError(http.StatusNotFound, "no published version yet")
	}
	if err != nil {
		l.Errorf("get latest published version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	out := toVersion(v)
	out.StorageUrl = ""
	return &types.LatestVersionResponse{Version: *out}, nil
}
