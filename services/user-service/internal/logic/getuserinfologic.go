// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package logic

import (
	"context"

	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/tappi/tappi/services/user-service/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetUserInfoLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetUserInfoLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetUserInfoLogic {
	return &GetUserInfoLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetUserInfoLogic) GetUserInfo(req *types.GetUserInfoRequest) (resp *types.ApiResponse, err error) {
	// Validate user ID
	if req.Id <= 0 {
		return &types.ApiResponse{
			Code:    400,
			Message: "invalid user ID",
		}, nil
	}

	// Query user info
	user, err := l.svcCtx.UserModel.FindOne(req.Id)
	if err != nil {
		l.Errorw("query user failed", logx.Field("user_id", req.Id), logx.Field("error", err))
		return &types.ApiResponse{
			Code:    404,
			Message: "user not found",
		}, nil
	}

	// Resolve nickname
	var nickname string
	if user.Nickname.Valid {
		nickname = user.Nickname.String
	} else {
		nickname = user.Username
	}

	// Email is visible only to its owner: return it only when the user_id
	// injected by the JWT middleware matches the target id, preventing
	// logged-in users from enumerating other users' emails.
	var email string
	if authId, _ := l.ctx.Value("user_id").(int64); authId == req.Id {
		email = user.Email
	}

	userInfo := &types.UserInfoResponse{
		Id:       user.Id,
		Username: user.Username,
		Email:    email,
		Nickname: nickname,
	}

	return &types.ApiResponse{
		Code:    200,
		Message: "fetched successfully",
		Data:    userInfo,
	}, nil
}
