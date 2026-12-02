package post

// GP-307 official announcement slot (F09): pin/unpin (moderation admins only) and the announcements entry
// aggregation (author_official posts, pinned first). Identity checks use AdminSet (precomputed from config).

import (
	"context"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PinPostLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPinPostLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PinPostLogic {
	return &PinPostLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// PinPost pins/unpins a post (idempotent; moderation admins only).
func (l *PinPostLogic) PinPost(req *types.PinPostReq) error {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return err
	}
	if req == nil || req.Id <= 0 {
		return httperr.BadRequest("post id required")
	}
	if !l.svcCtx.IsAdmin(userId) {
		return httperr.Forbidden("admin permission required")
	}
	return l.svcCtx.PostRepo.SetPinned(req.Id, req.Pinned)
}

type ListAnnouncementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListAnnouncementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListAnnouncementsLogic {
	return &ListAnnouncementsLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// ListAnnouncements is the announcements entry: official posts (pinned first, descending id), public read.
// Empty results are normalized to an empty slice, not nil.
func (l *ListAnnouncementsLogic) ListAnnouncements(req *types.AnnouncementsReq) (*types.PostsResp, error) {
	limit := int64(20)
	if req != nil && req.Limit > 0 {
		limit = req.Limit
	}
	posts := l.svcCtx.PostRepo.Announcements(limit)
	if posts == nil {
		posts = []types.Post{}
	}
	return &types.PostsResp{Posts: posts, Total: int64(len(posts))}, nil
}
