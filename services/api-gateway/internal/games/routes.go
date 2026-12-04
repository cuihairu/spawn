package games

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterGameProxyRoutes game-catalog reverse proxy (BFF phase one: unified mobile-app entry).
// Featured still goes through the own aggregation handler (/games/featured, with a limit fallback); here we add the
// list search and detail endpoints the App uses. Query (keyword/limit/offset) and path params are passed through verbatim.
func RegisterGameProxyRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	baseURL := serverCtx.Config.Upstreams.GameCatalog.BaseURL
	timeout := time.Millisecond * time.Duration(serverCtx.Config.Upstreams.GameCatalog.Timeout)
	upstream, err := proxy.NewUpstream(baseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/games", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id", Handler: h},
		// Ops tag maintenance (PATCH tags): Authorization header passthrough, auth enforced on the game-catalog side.
		{Method: http.MethodPatch, Path: "/games/:id/tags", Handler: h},
		{Method: http.MethodGet, Path: "/me", Handler: h},
		// GP-103 ops console and developer self-serve entry: Authorization header passthrough, role auth enforced on the game-catalog side.
		{Method: http.MethodPost, Path: "/admin/roles", Handler: h},
		{Method: http.MethodPost, Path: "/admin/partners", Handler: h},
		{Method: http.MethodGet, Path: "/admin/partners", Handler: h},
		{Method: http.MethodPatch, Path: "/admin/partners/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/games/:id/ownership", Handler: h},
		{Method: http.MethodGet, Path: "/admin/reviews", Handler: h},
		{Method: http.MethodPost, Path: "/admin/reviews/:id/decision", Handler: h},
		{Method: http.MethodPost, Path: "/admin/games/:id/publish", Handler: h},
		{Method: http.MethodPost, Path: "/admin/games/:id/unpublish", Handler: h},
		{Method: http.MethodGet, Path: "/admin/games/:id/versions", Handler: h},
		{Method: http.MethodPost, Path: "/admin/games/:id/versions/:versionId/publish", Handler: h},
		{Method: http.MethodPost, Path: "/admin/games/:id/versions/:versionId/revoke", Handler: h},
		{Method: http.MethodGet, Path: "/admin/audit", Handler: h},
		{Method: http.MethodGet, Path: "/partner/games", Handler: h},
		{Method: http.MethodPost, Path: "/partner/games/:id/submit", Handler: h},
		{Method: http.MethodPost, Path: "/partner/games/:id/versions", Handler: h},
		{Method: http.MethodGet, Path: "/partner/games/:id/versions", Handler: h},
		// GP-201 server catalog/top-up targets: public read + partner maintenance (auth enforced on the game-catalog side)
		{Method: http.MethodGet, Path: "/games/:id/servers", Handler: h},
		{Method: http.MethodPost, Path: "/partner/games/:id/servers", Handler: h},
		{Method: http.MethodGet, Path: "/partner/games/:id/servers", Handler: h},
		{Method: http.MethodPatch, Path: "/partner/games/:id/servers/:serverId", Handler: h},
		// GP-306 server-open reservations: player reserve/cancel/my reservations (Authorization header passthrough,
		// login and role enforced on the game-catalog side; S2S /internal/* is not exposed through the gateway)
		{Method: http.MethodPost, Path: "/games/:id/servers/:serverId/reserve", Handler: h},
		{Method: http.MethodDelete, Path: "/games/:id/servers/:serverId/reserve", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id/reservations/me", Handler: h},
		// GP-401 game reviews (F04): long review public read + rating/post review/edit review/report;
		// developer replies and report handling live on partner/admin routes, all auth enforced on the game-catalog side
		// GP-403 single-layer channel promotion (F22): promo link landing resolution and channel package download registration are public
		// and require no login (the landing page usually opens before login); channel registration/changes/toggling and effect counters are on
		// admin routes (Authorization header passthrough, role auth enforced on the game-catalog side).
		// S2S /internal/promo/* is not exposed through the gateway (internal token guard, service-to-service only).
		{Method: http.MethodGet, Path: "/promo/resolve", Handler: h},
		{Method: http.MethodPost, Path: "/promo/download-click", Handler: h},
		{Method: http.MethodPost, Path: "/admin/promo/channels", Handler: h},
		{Method: http.MethodGet, Path: "/admin/promo/channels", Handler: h},
		{Method: http.MethodPatch, Path: "/admin/promo/channels/:id", Handler: h},
		{Method: http.MethodPost, Path: "/admin/promo/channels/:id/status", Handler: h},
		{Method: http.MethodGet, Path: "/admin/promo/channels/:code/stats", Handler: h},
		{Method: http.MethodGet, Path: "/games/:id/reviews", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/rating", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/reviews", Handler: h},
		{Method: http.MethodPut, Path: "/games/:id/reviews/:reviewId", Handler: h},
		// GP-401 helpful votes on long reviews (POST casts / DELETE withdraws, auth enforced on the game-catalog side)
		{Method: http.MethodPost, Path: "/games/:id/reviews/:reviewId/vote", Handler: h},
		{Method: http.MethodDelete, Path: "/games/:id/reviews/:reviewId/vote", Handler: h},
		{Method: http.MethodPost, Path: "/games/:id/reviews/:reviewId/report", Handler: h},
		{Method: http.MethodPost, Path: "/partner/games/:id/reviews/:reviewId/reply", Handler: h},
		{Method: http.MethodGet, Path: "/admin/review-reports", Handler: h},
		{Method: http.MethodPost, Path: "/admin/review-reports/:id/handle", Handler: h},
		// GP-401 restore of removed reviews (admin surface, auth enforced on the game-catalog side)
		{Method: http.MethodPost, Path: "/admin/reviews/:id/restore", Handler: h},
		// GP-401 favorited games (F05): favorite/unfavorite are idempotent + my favorites
		{Method: http.MethodPost, Path: "/games/:id/favorite", Handler: h},
		{Method: http.MethodDelete, Path: "/games/:id/favorite", Handler: h},
		{Method: http.MethodGet, Path: "/me/favorites", Handler: h},
	})

	// GP-105 package channel: latest metadata is small JSON and goes through the plain reverse proxy; upload/download is
	// GB-scale traffic and goes through streaming passthrough (unbounded by the 1 MiB buffer/overall timeout), with auth,
	// roles and size caps all enforced on the game-catalog side.
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/games/:id/versions/latest", Handler: h},
	})
	stream := upstream.StreamingHandler()
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/games/:id/versions/:versionId/download", Handler: stream},
		{Method: http.MethodPost, Path: "/partner/games/:id/versions/:versionId/package", Handler: stream},
	})
}
