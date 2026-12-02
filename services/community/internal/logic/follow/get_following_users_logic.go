// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package follow

import (
	"context"

	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetFollowingUsersLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetFollowingUsersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetFollowingUsersLogic {
	return &GetFollowingUsersLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetFollowingUsers returns the ids of followed users (ascending). community does not own user profiles,
// names etc. are fetched by the client from user-service; an empty follow set returns an empty array, not null.
func (l *GetFollowingUsersLogic) GetFollowingUsers() (resp *types.FollowingUsersResp, err error) {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}

	ids := l.svcCtx.FollowRepo.ListFollowingUserIds(userId)
	if ids == nil {
		ids = []int64{}
	}

	return &types.FollowingUsersResp{UserIds: ids}, nil
}
