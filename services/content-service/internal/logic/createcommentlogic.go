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

type CreateCommentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateCommentLogic {
	return &CreateCommentLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreateCommentLogic) CreateComment(req *types.CreateCommentRequest) (resp *types.CreateCommentResponse, err error) {
	// Get the current user id and name from the context
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId == 0 {
		l.Logger.Error("failed to get user id from context")
		return nil, httperr.Unauthorized("authentication failed")
	}

	// Draft guides must not accept comments (avoid probing draft existence via the comment API)
	if req.TargetType == "guide" && req.TargetId > 0 {
		guide, err := l.svcCtx.GuideRepository.Get(req.TargetId)
		if err != nil {
			if errors.Is(err, model.ErrGuideNotFound) {
				return &types.CreateCommentResponse{
					Code:    http.StatusNotFound,
					Message: "guide not found",
				}, nil
			}
			l.Logger.Errorf("get guide failed: %v", err)
			return &types.CreateCommentResponse{
				Code:    http.StatusInternalServerError,
				Message: "failed to create comment",
			}, nil
		}
		if !guide.IsPublished {
			return &types.CreateCommentResponse{
				Code:    http.StatusNotFound,
				Message: "guide not found",
			}, nil
		}
	}

	username, ok := l.ctx.Value("username").(string)
	if !ok || username == "" {
		username = "未知用户" // i18n-keep
	}

	comment := &model.Comment{
		TargetType: req.TargetType,
		TargetId:   req.TargetId,
		UserId:     userId,
		UserName:   username,
		Content:    req.Content,
		ParentId:   req.ParentId,
		ReplyToId:  req.ReplyToId,
	}

	created, err := l.svcCtx.CommentRepository.Create(comment)
	if err != nil {
		l.Logger.Errorf("create comment failed: %v", err)
		return &types.CreateCommentResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to create comment",
		}, nil
	}

	return &types.CreateCommentResponse{
		Code:    http.StatusOK,
		Message: "comment created successfully",
		Data:    modelCommentToType(created),
	}, nil
}
