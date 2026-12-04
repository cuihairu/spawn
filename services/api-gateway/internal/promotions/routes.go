package promotions

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterPromotionsRoutes GP-301 activity/promotions config service reverse proxy (BFF: unified mobile
// entry). The activity-config admin surfaces are all small JSON and go through the plain reverse proxy; the Authorization header is passed through,
// with auth and roles enforced on the promotions side (authoritatively re-checked via game-catalog /me). When no upstream is configured,
// no routes are registered and the rest of the gateway is unaffected.
func RegisterPromotionsRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	cfg := serverCtx.Config.Upstreams.Promotions
	if cfg.BaseURL == "" {
		return
	}
	timeout := time.Millisecond * time.Duration(cfg.Timeout)
	upstream, err := proxy.NewUpstream(cfg.BaseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		// Activity-config admin surface: state machine draft→published→disabled→revise + version snapshots.
		{Method: http.MethodPost, Path: "/admin/activities", Handler: h},
		{Method: http.MethodPut, Path: "/admin/activities/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/activities/:id/publish", Handler: h},
		{Method: http.MethodPost, Path: "/admin/activities/:id/disable", Handler: h},
		{Method: http.MethodPost, Path: "/admin/activities/:id/revise", Handler: h},
		{Method: http.MethodGet, Path: "/admin/activities", Handler: h},
		{Method: http.MethodGet, Path: "/admin/activities/:id", Handler: h},
		{Method: http.MethodGet, Path: "/admin/activities/:id/versions", Handler: h},
		{Method: http.MethodGet, Path: "/admin/activity-audit", Handler: h},
		// GP-302 reward-grant ledger query. /internal/reward-evaluations is payments
		// S2S-only (HMAC-signed) and does not go through the gateway.
		{Method: http.MethodGet, Path: "/admin/reward-grants", Handler: h},
		// GP-304 gift packs: admin surface + player-side display/claim/my claims. The redemption callback
		// /internal/gift-pack-redemptions is game-server S2S (HMAC) and does not go through the gateway.
		{Method: http.MethodPost, Path: "/admin/gift-packs", Handler: h},
		{Method: http.MethodPut, Path: "/admin/gift-packs/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/gift-packs/:id/publish", Handler: h},
		{Method: http.MethodPost, Path: "/admin/gift-packs/:id/disable", Handler: h},
		{Method: http.MethodPost, Path: "/admin/gift-packs/:id/revise", Handler: h},
		{Method: http.MethodGet, Path: "/admin/gift-packs", Handler: h},
		{Method: http.MethodGet, Path: "/admin/gift-packs/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/gift-packs/:id/codes", Handler: h},
		{Method: http.MethodGet, Path: "/admin/gift-packs/:id/codes", Handler: h},
		{Method: http.MethodGet, Path: "/admin/gift-packs/:id/claims", Handler: h},
		{Method: http.MethodGet, Path: "/admin/gift-claims", Handler: h},
		{Method: http.MethodGet, Path: "/gift-packs", Handler: h},
		{Method: http.MethodGet, Path: "/gift-packs/:id", Handler: h},
		{Method: http.MethodPost, Path: "/gift-packs/:id/claim", Handler: h},
		{Method: http.MethodGet, Path: "/gift-claims/me", Handler: h},
		// GP-301 runtime consumption: player-side activity list (public read, summary shown for all audiences only).
		// /internal/games/:gameId/activities is game-server S2S (X-Internal-Token) and does not go through the gateway.
		{Method: http.MethodGet, Path: "/games/:gameId/activities", Handler: h},
	})
}
