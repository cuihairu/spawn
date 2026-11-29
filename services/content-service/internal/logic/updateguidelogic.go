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

type UpdateGuideLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateGuideLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateGuideLogic {
	return &UpdateGuideLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UpdateGuideLogic) UpdateGuide(req *types.UpdateGuideRequest) (resp *types.UpdateGuideResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId == 0 {
		return nil, httperr.Unauthorized("authentication failed")
	}

	guide, err := l.svcCtx.GuideRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.UpdateGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("get guide failed: %v", err)
		return &types.UpdateGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to fetch",
		}, nil
	}
	if guide.AuthorId != userId {
		return &types.UpdateGuideResponse{
			Code:    http.StatusForbidden,
			Message: "permission denied",
		}, nil
	}

	updates := make(map[string]interface{})

	if req.Title != "" {
		updates["title"] = req.Title
	}
	if req.Content != "" {
		updates["content"] = req.Content
	}
	if req.Summary != "" {
		updates["summary"] = req.Summary
	}
	if req.CoverImage != "" {
		updates["cover_image"] = req.CoverImage
	}
	if len(req.Tags) > 0 {
		updates["tags"] = req.Tags
	}
	if req.Format != "" {
		format := normalizeGuideFormat(req.Format)
		if format == "" {
			return &types.UpdateGuideResponse{
				Code:    http.StatusBadRequest,
				Message: "content format only supports text or markdown",
			}, nil
		}
		updates["format"] = format
	}

	updated, err := l.svcCtx.GuideRepository.Update(req.Id, updates)
	if err != nil {
		if errors.Is(err, model.ErrGuideNotFound) {
			return &types.UpdateGuideResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
		l.Logger.Errorf("update guide failed: %v", err)
		return &types.UpdateGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to update",
		}, nil
	}

	return &types.UpdateGuideResponse{
		Code:    http.StatusOK,
		Message: "updated successfully",
		Data:    modelGuideToType(updated),
	}, nil
}
