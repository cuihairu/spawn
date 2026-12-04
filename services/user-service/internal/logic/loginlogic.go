// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package logic

import (
	"context"
	"strconv"
	"time"

	"github.com/tappi/tappi/services/user-service/internal/analytics"
	"github.com/tappi/tappi/services/user-service/internal/httperr"
	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/tappi/tappi/services/user-service/internal/types"
	"github.com/tappi/tappi/services/user-service/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type LoginLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLoginLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LoginLogic {
	return &LoginLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *LoginLogic) Login(req *types.LoginRequest) (resp *types.ApiResponse, err error) {
	// Validate input
	if req.Username == "" {
		return nil, httperr.BadRequest("username is required")
	}

	if req.Password == "" {
		return nil, httperr.BadRequest("password is required")
	}

	// Find user
	user, err := l.svcCtx.UserModel.FindByUsername(req.Username)
	if err != nil {
		l.Errorw("user not found", logx.Field("username", req.Username))
		return nil, httperr.Unauthorized("invalid username or password")
	}

	// Verify password
	if !utils.CheckPassword(req.Password, user.Password) {
		l.Errorw("password verification failed", logx.Field("username", req.Username))
		return nil, httperr.Unauthorized("invalid username or password")
	}

	// Generate JWT token
	token, err := l.svcCtx.Auth.GenerateToken(user.Id, user.Username)
	if err != nil {
		l.Errorf("failed to generate token: %v", err)
		return nil, httperr.Internal("internal server error")
	}

	// Resolve nickname
	var nickname string
	if user.Nickname.Valid {
		nickname = user.Nickname.String
	} else {
		nickname = user.Username
	}

	l.Infow("user logged in successfully", logx.Field("username", req.Username), logx.Field("user_id", user.Id))

	// GP-402/F24: active fact event (login doubles as the activity heartbeat).
	// event_id embeds the date, so repeated logins by the same user on one
	// day count as a single active day (retention accounting); delivery is
	// async so a slow or down data-panel never delays the login response.
	// GP-403 first-activity channel attribution: carries the attribution
	// channel persisted at registration (empty = organic traffic), letting the
	// activity stage of the channel funnel be split per channel; analytics
	// anchors the first-active day on (user, first active date).
	if l.svcCtx.AnalyticsSvc != nil && l.svcCtx.AnalyticsSvc.Enabled() {
		now := time.Now().UTC()
		l.svcCtx.AnalyticsSvc.EmitAsync(analytics.Event{
			EventId:    "login:" + strconv.FormatInt(user.Id, 10) + ":" + now.Format("20060102"),
			EventType:  analytics.EventLogin,
			UserId:     user.Id,
			Channel:    user.PromoChannel,
			OccurredAt: now.Format(time.RFC3339),
		})
	}

	// Same business envelope as register: keep the token + user_info structure
	// inside data
	return &types.ApiResponse{
		Code:    200,
		Message: "login successful",
		Data: &types.LoginResponse{
			Token: token,
			UserInfo: &types.UserInfoResponse{
				Id:       user.Id,
				Username: user.Username,
				Email:    user.Email,
				Nickname: nickname,
			},
		},
	}, nil
}
