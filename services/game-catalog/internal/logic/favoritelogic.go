package logic

// GP-401 favorite game (F05): favorite/unfavorite is idempotent, and my-favorites reads back current game state; the favoriting
// audience is also the launch-notification audience (game_launch, fanned out on AdminLogic publish/approve listing transitions).

import (
	"context"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type FavoriteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewFavoriteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FavoriteLogic {
	return &FavoriteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FavoriteLogic) userID() int64 {
	id, _ := l.ctx.Value("user_id").(int64)
	return id
}

// Favorite favorites a game (idempotent: a repeat favorite yields created=false). Only listed games can be favorited
// (same policy as detail, does not leak the existence of unlisted games).
func (l *FavoriteLogic) Favorite(req *types.IdPathRequest) (*types.FavoriteGameResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	g, err := l.svcCtx.GameRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("query game failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query game")
	}
	if g.Status != model.GameStatusApproved {
		return nil, newAPIError(http.StatusNotFound, "game not found")
	}
	_, created, err := l.svcCtx.AdminRepository.AddFavorite(req.Id, userID)
	if err != nil {
		l.Errorf("add favorite game %s user %d failed: %v", req.Id, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to favorite")
	}
	return &types.FavoriteGameResponse{GameId: req.Id, Created: created}, nil
}

// Unfavorite removes a favorite (also succeeds when not favorited, idempotent).
func (l *FavoriteLogic) Unfavorite(req *types.IdPathRequest) error {
	userID := l.userID()
	if userID <= 0 {
		return newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := l.svcCtx.AdminRepository.RemoveFavorite(req.Id, userID); err != nil {
		l.Errorf("remove favorite game %s user %d failed: %v", req.Id, userID, err)
		return newAPIError(http.StatusInternalServerError, "failed to unfavorite")
	}
	return nil
}

// MyFavorites my favorites (newest first; favorite rows whose game was physically deleted are skipped without failing).
func (l *FavoriteLogic) MyFavorites() (*types.MyFavoritesResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	rows, err := l.svcCtx.AdminRepository.ListMyFavorites(userID, 100)
	if err != nil {
		l.Errorf("list favorites for user %d failed: %v", userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query favorites")
	}
	items := make([]types.FavoriteItemView, 0, len(rows))
	for _, f := range rows {
		g, err := l.svcCtx.GameRepository.Get(f.GameId)
		if err != nil {
			continue // game deleted: skip (favorite row kept)
		}
		items = append(items, types.FavoriteItemView{
			Game: toTypesGame(g), FavoritedAt: f.CreatedAt,
		})
	}
	return &types.MyFavoritesResponse{Items: items}, nil
}
