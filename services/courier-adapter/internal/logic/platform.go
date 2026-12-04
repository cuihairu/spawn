package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
)

// Platform-side helpers: the role authority lives in game-catalog (/me) and
// the user email in user-service (only visible to the owner, so the owner's own
// token is passed through). The adapter does not duplicate role/user data.

// platformClient a simple JSON GET client (carries X-Internal-Token with the
// request when token is non-empty, for S2S endpoints).
type platformClient struct {
	base  string
	token string
	hc    *http.Client
}

func newPlatformClient(base string, timeoutMs int64) *platformClient {
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	return &platformClient{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)}}
}

// catalogClient built from config (stateless, just new).
func catalogClient(svcCtx *svc.ServiceContext) *platformClient {
	return newPlatformClient(svcCtx.Config.GameCatalog.BaseURL, svcCtx.Config.GameCatalog.Timeout)
}

func userClient(svcCtx *svc.ServiceContext) *platformClient {
	return newPlatformClient(svcCtx.Config.UserService.BaseURL, svcCtx.Config.UserService.Timeout)
}

// paymentsClient the order-fact authority (GP-307 after-sales ticket orderId ownership check).
func paymentsClient(svcCtx *svc.ServiceContext) *platformClient {
	pc := newPlatformClient(svcCtx.Config.Payments.BaseURL, svcCtx.Config.Payments.Timeout)
	pc.token = svcCtx.Config.Payments.InternalToken
	return pc
}

// platformRole reads the platform role via game-catalog GET /me (single source of truth).
// Returns (role, partnerId, error); error is non-nil when the upstream is unreachable or unauthenticated.
func platformRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogClient(svcCtx).base+"/me", nil)
	if err != nil {
		return "", 0, err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := catalogClient(svcCtx).hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("game-catalog /me status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	var me struct {
		Role      string `json:"role"`
		PartnerId int64  `json:"partnerId"`
	}
	if err := json.Unmarshal(raw, &me); err != nil {
		return "", 0, fmt.Errorf("decode /me: %w", err)
	}
	return me.Role, me.PartnerId, nil
}

// requireAdminRole admin-plane role guard: platform_admin/operator are allowed through.
func requireAdminRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) error {
	role, _, err := platformRole(ctx, svcCtx, authHeader)
	if err != nil {
		return newAPIError(http.StatusBadGateway, "role service unavailable")
	}
	if role != "platform_admin" && role != "operator" {
		return newAPIError(http.StatusForbidden, "no permission to perform this action")
	}
	return nil
}

// fetchUserEmail reads the user's own email via user-service (passing the user's own token through).
// Failure/empty → empty string (the caller falls back to a placeholder email), so the binding main flow is not blocked.
func fetchUserEmail(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string, userID int64) string {
	url := fmt.Sprintf("%s/users/%d", userClient(svcCtx).base, userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := userClient(svcCtx).hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Email string `json:"email"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Code != 200 {
		return ""
	}
	return envelope.Data.Email
}

// placeholderEmail the Courier placeholder used when there is no platform email (integration design §1.3).
func placeholderEmail(userID int64) string {
	return fmt.Sprintf("spawn_%d@platform.invalid", userID)
}
