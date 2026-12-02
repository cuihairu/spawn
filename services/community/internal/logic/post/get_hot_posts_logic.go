// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package post

import (
	"context"
	"strings"

	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetHotPostsLogic struct {
	logx.Logger
	ctx        context.Context
	svcCtx     *svc.ServiceContext
	authHeader string
}

// NewGetHotPostsLogic: the hot list is a public endpoint, but a logged-in user's token can boost personalization
// (followed topics/authors x1.5): authHeader carries the raw Authorization header; missing or invalid tokens
// always fall back to the anonymous hot list without error.
func NewGetHotPostsLogic(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) *GetHotPostsLogic {
	return &GetHotPostsLogic{
		Logger:     logx.WithContext(ctx),
		ctx:        ctx,
		svcCtx:     svcCtx,
		authHeader: authHeader,
	}
}

func (l *GetHotPostsLogic) GetHotPosts(req *types.GetPostsReq) (resp *types.PostsResp, err error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	// Optional identity: valid token with a resolvable follow set -> personalized hot list; otherwise anonymous.
	if posts, personalized := l.hotForCaller(limit); personalized {
		return &types.PostsResp{Posts: posts, Total: int64(len(posts))}, nil
	}
	posts := l.svcCtx.PostRepo.Hot(limit)
	return &types.PostsResp{Posts: posts, Total: int64(len(posts))}, nil
}

// hotForCaller resolves the optional token and fetches the follow set; anonymous/invalid token/no follows all fall back
// to the anonymous hot list (personalized=false, saving two follow-table queries).
func (l *GetHotPostsLogic) hotForCaller(limit int64) ([]types.Post, bool) {
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l.authHeader), "Bearer"))
	if token == "" || l.svcCtx.Jwt == nil {
		return nil, false
	}
	claims, err := l.svcCtx.Jwt.ParseToken(token)
	if err != nil {
		return nil, false
	}
	topicIds := l.svcCtx.FollowRepo.ListFollowingTopicIds(claims.UserId)
	userIds := l.svcCtx.FollowRepo.ListFollowingUserIds(claims.UserId)
	if len(topicIds) == 0 && len(userIds) == 0 {
		return nil, false
	}
	return l.svcCtx.PostRepo.HotForUser(topicIds, userIds, limit), true
}
