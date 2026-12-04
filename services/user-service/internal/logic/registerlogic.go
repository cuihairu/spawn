// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package logic

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/user-service/internal/analytics"
	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/tappi/tappi/services/user-service/internal/types"
	"github.com/tappi/tappi/services/user-service/model"
	"github.com/tappi/tappi/services/user-service/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

type RegisterLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRegisterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegisterLogic {
	return &RegisterLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RegisterLogic) Register(req *types.RegisterRequest) (resp *types.ApiResponse, err error) {
	// Validate input
	if err := utils.ValidateUsername(req.Username); err != nil {
		return &types.ApiResponse{
			Code:    400,
			Message: err.Error(),
		}, nil
	}

	if err := utils.ValidateEmail(req.Email); err != nil {
		return &types.ApiResponse{
			Code:    400,
			Message: err.Error(),
		}, nil
	}

	if err := utils.ValidatePassword(req.Password); err != nil {
		return &types.ApiResponse{
			Code:    400,
			Message: err.Error(),
		}, nil
	}

	// Check whether the username already exists
	exists, err := l.svcCtx.UserModel.CheckUsernameExists(req.Username)
	if err != nil {
		l.Errorf("failed to check username: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "internal server error",
		}, nil
	}
	if exists {
		return &types.ApiResponse{
			Code:    409,
			Message: "username already exists",
		}, nil
	}

	// Check whether the email already exists
	exists, err = l.svcCtx.UserModel.CheckEmailExists(req.Email)
	if err != nil {
		l.Errorf("failed to check email: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "internal server error",
		}, nil
	}
	if exists {
		return &types.ApiResponse{
			Code:    409,
			Message: "email already registered",
		}, nil
	}

	// Hash the password
	hashedPassword, err := utils.HashPassword(req.Password)
	if err != nil {
		l.Errorf("failed to hash password: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "internal server error",
		}, nil
	}

	// Create the user
	user := &model.User{
		Username: req.Username,
		Email:    req.Email,
		Password: hashedPassword,
	}

	if req.Nickname != "" {
		user.Nickname.String = req.Nickname
		user.Nickname.Valid = true
	} else {
		user.Nickname.String = req.Username
		user.Nickname.Valid = true
	}

	if err := l.svcCtx.UserModel.Create(user); err != nil {
		l.Errorf("failed to create user: %v", err)
		return &types.ApiResponse{
			Code:    500,
			Message: "registration failed",
		}, nil
	}

	l.Infow("user registered successfully", logx.Field("username", req.Username), logx.Field("user_id", user.Id))

	// GP-403/F22: channel attribution. When the register request carries a
	// click_id, resolve the promo channel the click belongs to via
	// game-catalog; claim it only if the registration falls inside the
	// attribution window (one click is attributed once, never rewriting an
	// already-attributed click). Any failure is only logged; the registration
	// outcome is unaffected.
	occurredAt := time.Now().UTC().Format(time.RFC3339)
	channel := l.resolveChannel(req.ClickId, occurredAt, user.Id)

	// GP-403 first-activity channel attribution: persist the attributed
	// channel onto the user row (login fact events read it back and carry it,
	// enabling the first-activity stage of the channel funnel). An empty
	// string (organic traffic) is not written; write failures are only logged
	// and do not affect the registration result.
	if channel != "" {
		if err := l.svcCtx.UserModel.UpdatePromoChannel(user.Id, channel); err != nil {
			l.Errorf("failed to persist attribution channel user_id=%d: %v", user.Id, err)
		}
	}

	// GP-402/F24: registration fact event (first funnel stage). event_id is
	// derived from the user ID, so replays by the same user count as one
	// registration; fire-and-forget, the registration outcome is unaffected.
	if l.svcCtx.AnalyticsSvc != nil && l.svcCtx.AnalyticsSvc.Enabled() {
		l.svcCtx.AnalyticsSvc.Emit(analytics.Event{
			EventId:    "register:" + strconv.FormatInt(user.Id, 10),
			EventType:  analytics.EventRegister,
			UserId:     user.Id,
			Channel:    channel,
			OccurredAt: occurredAt,
		})
	}

	return &types.ApiResponse{
		Code:    200,
		Message: "registration successful",
		Data: map[string]interface{}{
			"user_id": user.Id,
		},
	}, nil
}

// resolveChannel GP-403/F22: resolve the registration source channel from the
// click_id. Returns the channel identifier; an empty string (organic traffic)
// is returned when click_id is empty, resolution fails, or the registration
// time is already outside that channel's attribution window. Attribution is a
// best-effort side path and never affects registration success because of a
// resolution failure.
//
// Compensation (local outbox): the attribution intent is first written to
// promo_attribution_outbox, then delivered synchronously; on failure it stays
// pending for the Relay to retry when game-catalog is unreachable (previously
// a synchronous failure permanently lost the attribution). Retry safety:
// game-catalog anchors its window verdict on the original registered_at and
// the user_id write-back is idempotent (one click, one attribution), so
// repeated resolutions neither double-count nor steal another user's
// attribution.
func (l *RegisterLogic) resolveChannel(clickID, registeredAt string, userID int64) string {
	clickID = strings.TrimSpace(clickID)
	if clickID == "" || l.svcCtx.GameCatalogClient == nil {
		return ""
	}
	outbox := l.svcCtx.PromoAttrOutbox
	attrKey := "attr:" + clickID + ":" + strconv.FormatInt(userID, 10)
	if outbox != nil {
		payload, _ := json.Marshal(map[string]any{
			"click_id":      clickID,
			"registered_at": registeredAt,
			"user_id":       userID,
		})
		now := time.Now().UTC().Format(time.RFC3339)
		if err := outbox.Enqueue(attrKey, clickID, userID, registeredAt, string(payload), now); err != nil {
			l.Errorf("failed to enqueue attribution intent click_id=%s: %v", clickID, err)
		}
	}
	res, err := l.svcCtx.GameCatalogClient.ResolvePromoClick(l.ctx, clickID, registeredAt, userID)
	if err != nil {
		l.Errorf("failed to resolve promo click click_id=%s: %v", clickID, err)
		return ""
	}
	if outbox != nil {
		// 2xx means accepted downstream (a deterministic result whether or not
		// the window matched; no retry needed)
		if err := outbox.MarkDelivered(attrKey, time.Now().UTC().Format(time.RFC3339)); err != nil {
			l.Errorf("failed to mark attribution intent delivered click_id=%s: %v", clickID, err)
		}
	}
	if res == nil || res.Channel == "" {
		return ""
	}
	if !res.InWindow {
		l.Infow("promo click outside the attribution window, treating as organic",
			logx.Field("click_id", clickID), logx.Field("channel", res.Channel))
		return ""
	}
	return res.Channel
}
