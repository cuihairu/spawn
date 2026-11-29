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

type PublishGuideLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPublishGuideLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PublishGuideLogic {
	return &PublishGuideLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PublishGuideLogic) PublishGuide(req *types.PublishGuideRequest) (resp *types.PublishGuideResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId == 0 {
		return nil, httperr.Unauthorized("authentication failed")
	}

	guide, err := l.svcCtx.GuideRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.PublishGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("get guide failed: %v", err)
		return &types.PublishGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to publish",
		}, nil
	}
	if guide.AuthorId != userId {
		return &types.PublishGuideResponse{
			Code:    http.StatusForbidden,
			Message: "permission denied",
		}, nil
	}

	err = l.svcCtx.GuideRepository.Publish(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.PublishGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("publish guide failed: %v", err)
		return &types.PublishGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to publish",
		}, nil
	}

	return &types.PublishGuideResponse{
		Code:    http.StatusOK,
		Message: "published successfully",
	}, nil
}
