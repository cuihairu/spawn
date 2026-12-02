// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package follow

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type FollowUserLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewFollowUserLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FollowUserLogic {
	return &FollowUserLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FollowUserLogic) FollowUser(req *types.FollowUserReq) (resp *types.CommonResp, err error) {
	userId, username, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	if req == nil || req.UserId <= 0 {
		return nil, httperr.BadRequest("user_id required")
	}
	if req.UserId == userId {
		return nil, httperr.BadRequest("cannot follow yourself")
	}

	// Re-following is idempotent and returns false: only the first follow notifies; write failures do not roll back the follow, log only.
	if followed := l.svcCtx.FollowRepo.FollowUser(userId, req.UserId); !followed {
		l.Infof("follow user %d by %d: already following, skip notification", req.UserId, userId)
	} else {
		notif := &types.Notification{
			UserId:    req.UserId,
			ActorId:   userId,
			ActorName: username,
			Type:      "follow_user",
			TargetId:  req.UserId,
			Content:   "关注了你", // i18n-keep
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if notifyErr := l.svcCtx.NotificationRepo.Create(notif); notifyErr != nil {
			l.Errorf("create follow notification for user %d: %v", req.UserId, notifyErr)
		} else {
			// WS real-time delivery (fire-and-forget; clients treat re-fetching the unread count as source of truth).
			l.svcCtx.Realtime.Publish("notification", []int64{req.UserId}, notif)
		}
	}
	return &types.CommonResp{Code: 0, Message: "ok"}, nil
}
