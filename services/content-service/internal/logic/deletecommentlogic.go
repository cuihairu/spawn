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

type DeleteCommentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDeleteCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DeleteCommentLogic {
	return &DeleteCommentLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DeleteCommentLogic) DeleteComment(req *types.DeleteCommentRequest) (resp *types.DeleteCommentResponse, err error) {
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId == 0 {
		return nil, httperr.Unauthorized("authentication failed")
	}

	comment, err := l.svcCtx.CommentRepository.Get(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrCommentNotFound) {
			return &types.DeleteCommentResponse{
				Code:    http.StatusNotFound,
				Message: "comment not found",
			}, nil
		}
		l.Logger.Errorf("get comment failed: %v", err)
		return &types.DeleteCommentResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to delete",
		}, nil
	}
	if comment.UserId != userId {
		return &types.DeleteCommentResponse{
			Code:    http.StatusForbidden,
			Message: "permission denied",
		}, nil
	}

	err = l.svcCtx.CommentRepository.Delete(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrCommentNotFound) {
			return &types.DeleteCommentResponse{
				Code:    http.StatusNotFound,
				Message: "comment not found",
			}, nil
		}
		l.Logger.Errorf("delete comment failed: %v", err)
		return &types.DeleteCommentResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to delete",
		}, nil
	}

	return &types.DeleteCommentResponse{
		Code:    http.StatusOK,
		Message: "deleted successfully",
	}, nil
}
