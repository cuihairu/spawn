package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/svc"
)

// Platform-side helpers: role authority lives in game-catalog (/me); the
// promotions service does not duplicate role data.

type platformClient struct {
	base string
	hc   *http.Client
}

func newPlatformClient(base string, timeoutMs int64) *platformClient {
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	return &platformClient{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)}}
}

func catalogClient(svcCtx *svc.ServiceContext) *platformClient {
	return newPlatformClient(svcCtx.Config.GameCatalog.BaseURL, svcCtx.Config.GameCatalog.Timeout)
}

// platformRole reads the platform role from game-catalog GET /me (single
// source of truth).
func platformRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogClient(svcCtx).base+"/me", nil)
	if err != nil {
		return "", err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := catalogClient(svcCtx).hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("game-catalog /me status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var me struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(raw, &me); err != nil {
		return "", fmt.Errorf("decode /me: %w", err)
	}
	return me.Role, nil
}

// requireAdminRole is the admin-surface role guard: platform_admin/operator
// pass; returns the role for auditing.
func requireAdminRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (string, error) {
	role, err := platformRole(ctx, svcCtx, authHeader)
	if err != nil {
		return "", newAPIError(http.StatusBadGateway, "role service unavailable")
	}
	if role != "platform_admin" && role != "operator" {
		return "", newAPIError(http.StatusForbidden, "permission denied for this operation")
	}
	return role, nil
}
