package adapter

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterCourierAdapterRoutes GP-201 Courier adapter reverse proxy (BFF:
// unified mobile entry). Game session tickets/redemption/cancel sync/mapping
// admin surfaces are all small JSON and go through the plain reverse proxy;
// the Authorization header is passed through, and auth/roles are enforced on
// the courier-adapter side (admin roles are authoritatively re-checked via
// game-catalog /me).
func RegisterCourierAdapterRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	cfg := serverCtx.Config.Upstreams.CourierAdapter
	if cfg.BaseURL == "" {
		// Not configured (e.g. standalone deployment without the adapter service), so no routes are registered; the rest of the gateway is unaffected.
		return
	}
	timeout := time.Millisecond * time.Duration(cfg.Timeout)
	upstream, err := proxy.NewUpstream(cfg.BaseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/games/:id/session", Handler: h},
		{Method: http.MethodPost, Path: "/session/redeem", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/account/delete", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/account/delete/cancel", Handler: h},
		// GP-307 support tickets (Courier SupportProvider adapter proxy; capability provisioned on demand)
		{Method: http.MethodPost, Path: "/games/:id/support/tickets", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id/support/tickets", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id/support/tickets/:ticketId", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/support/tickets/:ticketId/messages", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id/support/faq", Handler: h},
		{Method: http.MethodGet, Path: "/admin/games/:id/mapping", Handler: h},
		{Method: http.MethodPut, Path: "/admin/games/:id/mapping", Handler: h},
		// Audit read-back mounted on an in-domain path: the upstream path (/admin/audit) shares a name with the games group's (game-catalog) audit, so it is restored to the upstream path when forwarded via HandlerFor.
		{Method: http.MethodGet, Path: "/admin/courier/audit", Handler: upstream.HandlerFor("/admin/audit")},
	})
}
