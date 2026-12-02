// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package post

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type LikePostLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLikePostLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LikePostLogic {
	return &LikePostLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *LikePostLogic) LikePost(req *types.LikePostReq) (resp *types.CommonResp, err error) {
	if req == nil || req.Id <= 0 {
		return nil, httperr.BadRequest("id required")
	}
	userId, username, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	post, err := l.svcCtx.PostRepo.Like(req.Id, userId)
	if err != nil {
		return nil, err
	}

	// Notifies the post author (self-likes do not notify); unique-key dedup keeps repeat likes from spamming;
	// write failures do not roll back the like (same contract as the counter increment), log only.
	if post.AuthorId != userId {
		notif := &types.Notification{
			UserId:    post.AuthorId,
			ActorId:   userId,
			ActorName: username,
			Type:      "like_post",
			TargetId:  post.Id,
			Content:   "点赞了你的帖子《" + truncateRunes(post.Title, 30) + "》", // i18n-keep
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if err := l.svcCtx.NotificationRepo.Create(notif); err != nil {
			l.Errorf("create like notification for post %d: %v", post.Id, err)
		} else {
			// WS real-time delivery (fire-and-forget; clients treat re-fetching the unread count as source of truth,
			// frame content is display-only). Note unique-key dedup still reaches here: a repeat like
			// pushes one extra harmless frame — the unread count is unchanged after re-fetch.
			l.svcCtx.Realtime.Publish("notification", []int64{post.AuthorId}, notif)
		}
	}

	return &types.CommonResp{Code: 0, Message: "ok"}, nil
}

// truncateRunes truncates a string by runes (keeps notification summaries bounded; counts characters, not bytes).
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
