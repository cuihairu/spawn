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

type UnfavoriteGuideLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUnfavoriteGuideLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UnfavoriteGuideLogic {
	return &UnfavoriteGuideLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UnfavoriteGuideLogic) UnfavoriteGuide(req *types.FavoriteGuideRequest) (resp *types.FavoriteGuideResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId <= 0 {
		return nil, httperr.Unauthorized("please sign in first")
	}

	if _, err := l.svcCtx.GuideRepository.Get(req.Id); err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.FavoriteGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("get guide failed: %v", err)
		return &types.FavoriteGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to unfavorite",
		}, nil
	}

	// Idempotent: unfavoriting an item that is not favorited still succeeds
	if err := l.svcCtx.FavoriteRepository.Remove(userId, req.Id); err != nil {
		l.Logger.Errorf("remove favorite failed: %v", err)
		return &types.FavoriteGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to unfavorite",
		}, nil
	}

	count, err := l.svcCtx.FavoriteRepository.CountByGuide(req.Id)
	if err != nil {
		l.Logger.Errorf("count favorites failed: %v", err)
		count = 0
	}

	return &types.FavoriteGuideResponse{
		Code:      http.StatusOK,
		Message:   "unfavorited successfully",
		Favorited: false,
		Count:     count,
	}, nil
}
