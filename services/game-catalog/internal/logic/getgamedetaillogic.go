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

type GetGameDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetGameDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetGameDetailLogic {
	return &GetGameDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetGameDetailLogic) GetGameDetail(req *types.GetGameDetailRequest) (*types.GameDetailResponse, error) {
	game, err := l.svcCtx.GameRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("query game failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query")
	}

	// Public detail only exposes listed games; in-review/rejected/offline games are viewed via the admin or partner console.
	if game.Status != model.GameStatusApproved {
		return nil, newAPIError(http.StatusNotFound, "game not found")
	}

	// GP-401 player rating aggregate (separate from the admin editorial score, F04)
	summary, err := l.svcCtx.AdminRepository.GetRatingSummary(req.Id)
	if err != nil {
		l.Errorf("query rating summary failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query rating")
	}

	return &types.GameDetailResponse{
		Game:   toTypesGame(game),
		Rating: types.RatingSummaryView{Average: summary.Average, Count: summary.Count},
	}, nil
}

// ListServers public server list (GP-201 top-up targets): same policy as detail, open only to listed
// games; closed servers are not exposed (reconciliation for offline-server top-ups is visible only in the partner console).
func (l *GetGameDetailLogic) ListServers(req *types.GetGameDetailRequest) (*types.ServerListResponse, error) {
	game, err := l.svcCtx.GameRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("query game failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query")
	}
	if game.Status != model.GameStatusApproved {
		return nil, newAPIError(http.StatusNotFound, "game not found")
	}
	servers, err := l.svcCtx.AdminRepository.ListGameServers(req.Id, false)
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
