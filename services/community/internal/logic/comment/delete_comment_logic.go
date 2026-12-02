package comment

import (
	"context"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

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

// DeleteComment deletes a comment (author only): the path is a post sub-resource,
// DELETE /api/v1/posts/:id/comments/:cid, where cid must belong to post id;
// same permission denied semantics as post deletion; comment_count is not decremented (same monotonic
// accumulation contract as like counts; reads treat the list as truth).
func (l *DeleteCommentLogic) DeleteComment(req *types.DeleteCommentReq) (resp *types.CommonResp, err error) {
	if req == nil || req.CommentId <= 0 {
		return nil, httperr.BadRequest("comment id required")
	}
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}

	comment, err := l.svcCtx.CommentRepo.GetByID(req.CommentId)
	if err != nil {
		return nil, err
	}
	if req.Id > 0 && comment.PostId != req.Id {
		return nil, httperr.BadRequest("comment belongs to another post")
	}
	if comment.AuthorId != userId {
		return nil, httperr.Forbidden("permission denied")
	}

	if err := l.svcCtx.CommentRepo.Delete(req.CommentId); err != nil {
		return nil, err
	}
	return &types.CommonResp{Code: 0, Message: "ok"}, nil
}
