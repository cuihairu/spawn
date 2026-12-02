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

type MarkNotificationReadLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMarkNotificationReadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MarkNotificationReadLogic {
	return &MarkNotificationReadLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// MarkNotificationRead marks one notification read (idempotent; not owner/not found -> 404 envelope).
// On success it broadcasts a notification.read receipt (with the remaining unread count), syncing badges on other devices instantly.
func (l *MarkNotificationReadLogic) MarkNotificationRead(req *types.NotificationIdReq) (resp *types.CommonResp, err error) {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}

	if err := l.svcCtx.NotificationRepo.MarkRead(userId, req.Id); err != nil {
		return nil, err
	}

	if n, err := l.svcCtx.NotificationRepo.CountUnread(userId); err == nil {
		l.svcCtx.Realtime.Publish("notification.read", []int64{userId}, map[string]any{"unread_count": n})
	} else {
		l.Errorf("count unread after mark read: %v", err)
	}

	return &types.CommonResp{Code: 0, Message: "ok"}, nil
}
