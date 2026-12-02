// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package notification

import (
	"context"

	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type MarkAllReadLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMarkAllReadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MarkAllReadLogic {
	return &MarkAllReadLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// MarkAllRead marks all of the current user's unread notifications read (idempotent; returns ok even with no unread).
func (l *MarkAllReadLogic) MarkAllRead() (resp *types.CommonResp, err error) {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}

	if err := l.svcCtx.NotificationRepo.MarkAllRead(userId); err != nil {
		return nil, err
	}

	// Read receipt broadcast: every online connection of the user (other devices) re-fetches the unread count on receipt, so badges
	// zero out across devices instantly; the frame is just a signal, the server holds the numbers (idempotent replays are harmless).
	l.svcCtx.Realtime.Publish("notification.read", []int64{userId}, map[string]any{"unread_count": 0})

	return &types.CommonResp{Code: 0, Message: "ok"}, nil
}
