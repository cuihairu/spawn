package logic

import (
	"context"
	"net/http"

	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/tappi/tappi/services/content-service/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetFavoriteStatusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetFavoriteStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetFavoriteStatusLogic {
	return &GetFavoriteStatusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetFavoriteStatus queries the current user's favorite status for a guide.
// Anonymous access only returns the total favorite count (favorited=false);
// the personal status is provided only when signed in (optional token via
// AuthMiddleware).
func (l *GetFavoriteStatusLogic) GetFavoriteStatus(req *types.FavoriteGuideRequest) (resp *types.FavoriteGuideResponse, err error) {
	count, err := l.svcCtx.FavoriteRepository.CountByGuide(req.Id)
	if err != nil {
		l.Logger.Errorf("count favorites failed: %v", err)
		return &types.FavoriteGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to get favorite status",
		}, nil
	}

	favorited := false
	userId, ok := l.ctx.Value("user_id").(int64)
	if ok && userId > 0 {
		exists, err := l.svcCtx.FavoriteRepository.Exists(userId, req.Id)
		if err != nil {
			l.Logger.Errorf("check favorite failed: %v", err)
			return &types.FavoriteGuideResponse{
				Code:    http.StatusInternalServerError,
				Message: "failed to get favorite status",
			}, nil
		}
		favorited = exists
	}

	return &types.FavoriteGuideResponse{
		Code:      http.StatusOK,
		Message:   "fetched successfully",
		Favorited: favorited,
		Count:     count,
	}, nil
}
