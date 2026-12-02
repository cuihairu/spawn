// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package message

import (
	"context"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type MarkDMThreadReadLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMarkDMThreadReadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MarkDMThreadReadLogic {
	return &MarkDMThreadReadLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// MarkDMThreadRead marks a thread read (idempotent); on success it broadcasts a
// `message.read` receipt (with the remaining unread count) to all of the user's connections, syncing badges across devices instantly.
func (l *MarkDMThreadReadLogic) MarkDMThreadRead(req *types.DMThreadReadReq) (resp *types.UnreadCountResp, err error) {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	if req.PeerId <= 0 {
		return nil, httperr.BadRequest("peer id is required")
	}

	if _, err := l.svcCtx.MessageRepo.MarkPeerRead(userId, req.PeerId); err != nil {
		return nil, err
	}

	// Unread-count failure must surface as an error: silently falling back to 0 would zero out badges on other devices.
	remaining, err := l.svcCtx.MessageRepo.CountUnread(userId)
	if err != nil {
		l.Errorf("count unread after mark dm read: %v", err)
		return nil, httperr.Internal("count unread failed")
	}

	l.svcCtx.Realtime.Publish("message.read", []int64{userId}, map[string]any{
		"unread_count": remaining,
		"peer_id":      req.PeerId,
	})

	return &types.UnreadCountResp{Count: remaining}, nil
}
