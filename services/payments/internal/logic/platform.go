package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tappi/tappi/services/payments/internal/svc"
)

// Platform-side helpers: the role authority lives in game-catalog (/me); the
// adaptation service does not copy role data.

// errGameOwnershipMissing the game has no active ownership record (none or
// revoked): platform self-operated products are stored under partner 0; when
// the admin surface explicitly declares a partner, that is mutually exclusive
// with this error.
var errGameOwnershipMissing = errors.New("game ownership missing or revoked")

// catalogGameOwnership S2S query of the game's authoritative ownership
// (GP-202 F15 merchant ownership verification): the product partner_id is the
// ownership key for settlement splits; admin input is not trusted and
// game-catalog game_ownership is the source of truth
// (GET /internal/games/:id/ownership, X-Internal-Token shares the same value as
// every service's INTERNAL_TOKEN). 404 = no ownership record; non-active
// (revoked) is also treated as no ownership; any other non-200 / network
// failure = fail closed (if it cannot be verified, ownership must not be
// stored).
func catalogGameOwnership(ctx context.Context, svcCtx *svc.ServiceContext, gameID string) (int64, error) {
	c := catalogClient(svcCtx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.base+"/internal/games/"+url.PathEscape(gameID)+"/ownership", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Internal-Token", svcCtx.Config.Internal.Token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return 0, errGameOwnershipMissing
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("game-catalog ownership status %d: %s", resp.StatusCode, string(raw))
	}
	var o struct {
		PartnerId int64  `json:"partner_id"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return 0, fmt.Errorf("decode ownership: %w", err)
	}
	if o.Status != "active" {
		return 0, errGameOwnershipMissing
	}
	return o.PartnerId, nil
}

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

// platformRole reads the platform role via game-catalog GET /me (single source of truth).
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
		Role string `json:"role"`
		// Partner id: the game-catalog /me field name is partner_id
		// (MeResponse); historically it was deserialized as partnerId, and the
		// GP-404 partner self-service surface reads partner_id.
		PartnerId int64 `json:"partner_id"`
	}
	if err := json.Unmarshal(raw, &me); err != nil {
		return "", 0, fmt.Errorf("decode /me: %w", err)
	}
	return me.Role, me.PartnerId, nil
}

// requireAdminRole admin surface role guard: platform_admin/operator pass.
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

// requirePartnerRole partner self-service role guard (GP-404): the role must be
// partner and a partner id must be bound (game-catalog /me is the authoritative
// decision; client claims are not trusted). An unbound partner returns 0 and
// the caller rejects with 403 — a partner-role account with no ownership must
// not see any settlement data.
func requirePartnerRole(ctx context.Context, svcCtx *svc.ServiceContext, authHeader string) (int64, error) {
	role, partnerID, err := platformRole(ctx, svcCtx, authHeader)
	if err != nil {
		return 0, newAPIError(http.StatusBadGateway, "role service unavailable")
	}
	if role != "partner" {
		return 0, newAPIError(http.StatusForbidden, "no permission to perform this action")
	}
	if partnerID <= 0 {
		return 0, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	return partnerID, nil
}

// catalogServerOpen validates a top-up target: serverId must appear in the
// game-catalog public server list for that game (the public list is only
// available for published games and hides closed servers, see GP-201 scope),
// and the status must be open (maintenance/closed cannot be topped up). When
// the catalog is unreachable it fails closed — if the top-up target cannot be
// verified, no deliverable order should be allowed.
func catalogServerOpen(ctx context.Context, svcCtx *svc.ServiceContext, gameID string, serverID int64) (bool, error) {
	c := catalogClient(svcCtx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/games/"+url.PathEscape(gameID)+"/servers", nil)
	if err != nil {
		return false, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return false, fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("game-catalog servers status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}
	var list struct {
		Items []struct {
			Id     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, fmt.Errorf("decode servers: %w", err)
	}
	for _, s := range list.Items {
		if s.Id == serverID {
			return s.Status == "open", nil
		}
	}
	return false, nil
}
