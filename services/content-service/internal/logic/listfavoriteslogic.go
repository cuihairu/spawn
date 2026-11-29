package logic

import (
	"context"
	"net/http"

	"github.com/tappi/tappi/services/content-service/internal/httperr"
	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/tappi/tappi/services/content-service/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListFavoritesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListFavoritesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListFavoritesLogic {
	return &ListFavoritesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// ListFavorites lists the guides favorited by the current signed-in user
// (newest first by favorite time).
func (l *ListFavoritesLogic) ListFavorites(req *types.ListFavoritesRequest) (resp *types.ListGuidesResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId <= 0 {
		return nil, httperr.Unauthorized("please sign in first")
	}

	if req.Page < 1 {
		req.Page = 1
	}
	if req.PageSize < 1 {
		req.PageSize = 20
	}

	guides, total, err := l.svcCtx.FavoriteRepository.ListByUser(userId, req.PageSize, (req.Page-1)*req.PageSize)
	if err != nil {
		l.Logger.Errorf("list favorites failed: %v", err)
		return &types.ListGuidesResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to get favorite list",
		}, nil
	}

	return &types.ListGuidesResponse{
		Code:    http.StatusOK,
		Message: "fetched successfully",
		Data:    modelGuidesToTypes(guides),
		Total:   total,
		Page:    req.Page,
	}, nil
}
