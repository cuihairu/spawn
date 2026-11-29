package logic

import (
	"context"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/content-service/internal/httperr"
	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/tappi/tappi/services/content-service/internal/types"
	"github.com/tappi/tappi/services/content-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type FavoriteGuideLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewFavoriteGuideLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FavoriteGuideLogic {
	return &FavoriteGuideLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FavoriteGuideLogic) FavoriteGuide(req *types.FavoriteGuideRequest) (resp *types.FavoriteGuideResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId <= 0 {
		return nil, httperr.Unauthorized("please sign in first")
	}

	guide, err := l.svcCtx.GuideRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.FavoriteGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("get guide failed: %v", err)
		return &types.FavoriteGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to favorite",
		}, nil
	}
	if !guide.IsPublished {
		return &types.FavoriteGuideResponse{
			Code:    http.StatusNotFound,
			Message: "guide not found",
		}, nil
	}

	if err := l.svcCtx.FavoriteRepository.Add(userId, req.Id); err != nil {
		l.Logger.Errorf("add favorite failed: %v", err)
		return &types.FavoriteGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to favorite",
		}, nil
	}

	count, err := l.svcCtx.FavoriteRepository.CountByGuide(req.Id)
	if err != nil {
		l.Logger.Errorf("count favorites failed: %v", err)
		count = 0
	}

	return &types.FavoriteGuideResponse{
		Code:      http.StatusOK,
		Message:   "favorited successfully",
		Favorited: true,
		Count:     count,
	}, nil
}
