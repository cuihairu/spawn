// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package logic

import (
	"context"

	"github.com/tappi/tappi/services/user-service/internal/httperr"
	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/tappi/tappi/services/user-service/internal/types"
	"github.com/tappi/tappi/services/user-service/model"
	"github.com/tappi/tappi/services/user-service/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateUserInfoLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUpdateUserInfoLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateUserInfoLogic {
	return &UpdateUserInfoLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UpdateUserInfoLogic) UpdateUserInfo(req *types.UpdateUserInfoRequest) (resp *types.ApiResponse, err error) {
	// Validate user ID
	if req.Id <= 0 {
		return &types.ApiResponse{
			Code:    400,
			Message: "invalid user ID",
		}, nil
	}

	// Authorization guard: 403 when the user_id injected by the JWT middleware
	// differs from the target (users may only update their own profile).
	if authId, _ := l.ctx.Value("user_id").(int64); authId != req.Id {
		l.Errorw("unauthorized profile update rejected", logx.Field("auth_user_id", authId), logx.Field("target_user_id", req.Id))
		return nil, httperr.Forbidden("cannot modify another user's profile")
	}

	// Validate email format
	if req.Email != "" {
		if err := utils.ValidateEmail(req.Email); err != nil {
			return &types.ApiResponse{
				Code:    400,
				Message: err.Error(),
			}, nil
		}
	}

	// Check whether the user exists
	user, err := l.svcCtx.UserModel.FindOne(req.Id)
	if err != nil {
		l.Errorw("query user failed", logx.Field("user_id", req.Id), logx.Field("error", err))
		return &types.ApiResponse{
			Code:    404,
			Message: "user not found",
		}, nil
	}

	// Update user info
	updateUser := &model.User{
		Id:    req.Id,
		Email: req.Email,
	}

	if req.Nickname != "" {
		updateUser.Nickname.String = req.Nickname
		updateUser.Nickname.Valid = true
	} else {
		updateUser.Nickname.String = user.Username
		updateUser.Nickname.Valid = true
	}

	if err := l.svcCtx.UserModel.Update(updateUser); err != nil {
		l.Errorf("failed to update user info: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "update failed",
		}, nil
	}

	// Fetch the updated user info
	updatedUser, err := l.svcCtx.UserModel.FindOne(req.Id)
	if err != nil {
		l.Errorf("failed to fetch updated user info: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "updated successfully but failed to fetch info",
		}, nil
	}

	// Resolve nickname
	var nickname string
	if updatedUser.Nickname.Valid {
		nickname = updatedUser.Nickname.String
	} else {
		nickname = updatedUser.Username
	}

	userInfo := &types.UserInfoResponse{
		Id:       updatedUser.Id,
		Username: updatedUser.Username,
		Email:    updatedUser.Email,
		Nickname: nickname,
	}

	l.Infow("user info updated successfully", logx.Field("user_id", req.Id))

	return &types.ApiResponse{
		Code:    200,
		Message: "update successful",
		Data:    userInfo,
	}, nil
}
