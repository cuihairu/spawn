package payments

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterPaymentsRoutes GP-202 payments service reverse proxy (BFF: unified mobile entry).
// Product config/order placement/order queries/callbacks are all small JSON and go through the plain reverse proxy; the Authorization header is passed through, with auth and roles enforced on the payments side (admin roles authoritatively re-checked via game-catalog /me).
func RegisterPaymentsRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	cfg := serverCtx.Config.Upstreams.Payments
	if cfg.BaseURL == "" {
		// Not configured (e.g. standalone deployment without the payments service), so no routes are registered; the rest of the gateway is unaffected.
		return
	}
	timeout := time.Millisecond * time.Duration(cfg.Timeout)
	upstream, err := proxy.NewUpstream(cfg.BaseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/games/:gameId/orders", Handler: h},
		{Method: http.MethodGet, Path: "/games/:gameId/orders/:orderId", Handler: h},
		{Method: http.MethodGet, Path: "/games/:gameId/skus", Handler: h},
		{Method: http.MethodPost, Path: "/admin/products/:id", Handler: h},
		{Method: http.MethodPatch, Path: "/admin/products/:id/enabled", Handler: h},
		{Method: http.MethodGet, Path: "/admin/games/:gameId/products", Handler: h},
		// GP-202 deployment-side SKU registration (price sheets registered/repriced via the courier admin surface; an un-wired 503 is returned on the payments side)
		{Method: http.MethodPost, Path: "/admin/games/:gameId/products/sync", Handler: h},
		// GP-203 delivery surface: game-server delivery endpoint config + delivery list/redelivery (admin-surface role guard
		// authoritatively enforced on the payments side via game-catalog /me). /internal/deliveries is S2S-only and does not go through the gateway (it is called by the in-process Deliver hook with keys configured).
		{Method: http.MethodPut, Path: "/admin/games/:gameId/delivery", Handler: h},
		{Method: http.MethodGet, Path: "/admin/games/:gameId/delivery", Handler: h},
		{Method: http.MethodGet, Path: "/admin/deliveries", Handler: h},
		{Method: http.MethodPost, Path: "/admin/deliveries/:orderId/redeliver", Handler: h},
		{Method: http.MethodPatch, Path: "/admin/deliveries/:orderId/target", Handler: h},
		// GP-204 order surface: player my-orders list + ops order projection search/detail/refund/audit.
		{Method: http.MethodGet, Path: "/games/:gameId/orders", Handler: h},
		{Method: http.MethodGet, Path: "/admin/orders", Handler: h},
		{Method: http.MethodGet, Path: "/admin/orders/:orderId", Handler: h},
		{Method: http.MethodPost, Path: "/admin/orders/:orderId/refund", Handler: h},
		// GP-204 reconciliation redelivery of stalled orders (executed synchronously by the courier admin surface; an un-wired 503 is returned on the payments side)
		{Method: http.MethodPost, Path: "/admin/orders/:orderId/redeliver", Handler: h},
		{Method: http.MethodGet, Path: "/admin/refunds", Handler: h},
		// Audit read-back mounted on an in-domain path: the upstream path (/admin/audit) shares a name with the games group's (game-catalog) audit, so it is restored to the upstream path when forwarded via HandlerFor.
		{Method: http.MethodGet, Path: "/admin/payments/audit", Handler: upstream.HandlerFor("/admin/audit")},
		// GP-205 vendor statements: generate/list/detail/settlement entry/confirm/export.
		{Method: http.MethodPost, Path: "/admin/statements", Handler: h},
		{Method: http.MethodGet, Path: "/admin/statements", Handler: h},
		{Method: http.MethodGet, Path: "/admin/statements/:id", Handler: h},
		{Method: http.MethodPut, Path: "/admin/statements/:id/settlement", Handler: h},
		{Method: http.MethodPost, Path: "/admin/statements/:id/confirm", Handler: h},
		{Method: http.MethodPost, Path: "/admin/statements/:id/resolve", Handler: h},
		// GP-404 dispute round timeline (versioned audit-trail query, admin surface)
		{Method: http.MethodGet, Path: "/admin/statements/:id/disputes", Handler: h},
		{Method: http.MethodGet, Path: "/admin/statements/:id/export", Handler: h},
		// GP-404 partner self-serve statement confirmation and settlement differences (role partner + partner_id row-level
		// isolation enforced on the payments side; /internal/deliveries still does not go through the gateway).
		{Method: http.MethodGet, Path: "/partner/statements", Handler: h},
		{Method: http.MethodGet, Path: "/partner/statements/differences", Handler: h},
		{Method: http.MethodGet, Path: "/partner/statements/:id", Handler: h},
		{Method: http.MethodGet, Path: "/partner/statements/:id/export", Handler: h},
		{Method: http.MethodPost, Path: "/partner/statements/:id/confirm", Handler: h},
		{Method: http.MethodPost, Path: "/partner/statements/:id/dispute", Handler: h},
		// GP-305 coupons: player claim/my coupons + admin-surface definition/state machine/list.
		{Method: http.MethodPost, Path: "/coupons/:id/claim", Handler: h},
		{Method: http.MethodGet, Path: "/coupons/my", Handler: h},
		{Method: http.MethodPost, Path: "/admin/coupons", Handler: h},
		{Method: http.MethodPut, Path: "/admin/coupons/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/publish", Handler: h},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/disable", Handler: h},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/revise", Handler: h},
		{Method: http.MethodGet, Path: "/admin/coupons", Handler: h},
		{Method: http.MethodGet, Path: "/admin/coupons/:id", Handler: h},
		{Method: http.MethodPost, Path: "/callback/:channel", Handler: h},
	})
}
