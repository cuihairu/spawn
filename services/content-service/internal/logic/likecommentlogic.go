package logic

import (
	"context"
	"errors"
	"net/http"

	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/tappi/tappi/services/content-service/internal/types"
	"github.com/tappi/tappi/services/content-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type LikeCommentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLikeCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LikeCommentLogic {
	return &LikeCommentLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *LikeCommentLogic) LikeComment(req *types.LikeCommentRequest) (resp *types.LikeCommentResponse, err error) {
	comment, err := l.svcCtx.CommentRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrCommentNotFound) {
			return &types.LikeCommentResponse{
				Code:    http.StatusNotFound,
				Message: "comment not found",
			}, nil
		}
		l.Logger.Errorf("get comment failed: %v", err)
		return &types.LikeCommentResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to like",
		}, nil
	}

	// Treat a comment attached to a draft guide as nonexistent
	if comment.TargetType == "guide" && comment.TargetId > 0 {
		guide, err := l.svcCtx.GuideRepository.Get(comment.TargetId)
		if err != nil {
			if errors.Is(err, model.ErrGuideNotFound) {
				return &types.LikeCommentResponse{
					Code:    http.StatusNotFound,
					Message: "comment not found",
				}, nil
			}
			l.Logger.Errorf("get guide failed: %v", err)
			return &types.LikeCommentResponse{
				Code:    http.StatusInternalServerError,
				Message: "failed to like",
			}, nil
		}
		if !guide.IsPublished {
			return &types.LikeCommentResponse{
				Code:    http.StatusNotFound,
				Message: "comment not found",
			}, nil
		}
	}

	likes, err := l.svcCtx.CommentRepository.Like(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrCommentNotFound) {
			return &types.LikeCommentResponse{
				Code:    http.StatusNotFound,
				Message: "comment not found",
			}, nil
		}
		l.Logger.Errorf("like comment failed: %v", err)
		return &types.LikeCommentResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to like",
		}, nil
	}

	return &types.LikeCommentResponse{
		Code:    http.StatusOK,
		Message: "liked successfully",
		Likes:   likes,
	}, nil
}
