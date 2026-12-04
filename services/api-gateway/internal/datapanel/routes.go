package datapanel

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterDataPanelProxyRoutes data-panel reverse proxy: stats queries pass through publicly;
// ingestion auth for POST /stats/records (Bearer passthrough) is validated by data-panel,
// the gateway only forwards, same shape as the community comment routes.
func RegisterDataPanelProxyRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	baseURL := serverCtx.Config.Upstreams.DataPanel.BaseURL
	timeout := time.Millisecond * time.Duration(serverCtx.Config.Upstreams.DataPanel.Timeout)
	upstream, err := proxy.NewUpstream(baseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/api/v1/stats/users/:user_id/summary", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/stats/users/:user_id/games", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/stats/users/:user_id/games/:game_id", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/stats/records", Handler: h},
		// GP-402 analytics queries (F24): funnel/retention/activity effect/reconciliation.
		// Authorization header passthrough; login and AdminUserIds allowlist auth are enforced on the data-panel side;
		// the S2S ingestion endpoint /internal/events is not exposed through the gateway.
		{Method: http.MethodGet, Path: "/api/v1/analytics/overview", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/analytics/funnel", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/analytics/retention", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/analytics/activities/:id/effect", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/analytics/reconciliation", Handler: h},
		// GP-403 channel effects (F22): per-channel registration/deduped users/payment aggregates, matching the
		// channel-package tracking shape (login and AdminUserIds allowlist auth enforced on the data-panel side)
		{Method: http.MethodGet, Path: "/api/v1/analytics/channels", Handler: h},
		// GP-404 partner self-serve data (role partner + partner_id row-level isolation enforced on the data-panel side)
		{Method: http.MethodGet, Path: "/api/v1/analytics/partner", Handler: h},
	})
}
