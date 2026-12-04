// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package handler

import (
	"net/http"

	"github.com/tappi/tappi/services/data-panel/internal/handler/analytics"
	"github.com/tappi/tappi/services/data-panel/internal/handler/stats"
	"github.com/tappi/tappi/services/data-panel/internal/svc"

	"github.com/zeromicro/go-zero/rest"
)

func RegisterHandlers(server *rest.Server, serverCtx *svc.ServiceContext) {
	// Public read routes: the stats panel is read-only display data
	server.AddRoutes(
		[]rest.Route{
			{
				Method:  http.MethodGet,
				Path:    "/stats/users/:user_id/summary",
				Handler: stats.GetSummaryHandler(serverCtx),
			},
			{
				Method:  http.MethodGet,
				Path:    "/stats/users/:user_id/games",
				Handler: stats.ListGameStatsHandler(serverCtx),
			},
			{
				Method:  http.MethodGet,
				Path:    "/stats/users/:user_id/games/:game_id",
				Handler: stats.GetGameStatHandler(serverCtx),
			},
		},
		rest.WithPrefix("/api/v1"),
	)

	// Protected routes: stats ingestion requires a Bearer token (issued by user-service)
	server.AddRoutes(
		rest.WithMiddlewares(
			[]rest.Middleware{serverCtx.Auth},
			[]rest.Route{
				{
					Method:  http.MethodPost,
					Path:    "/stats/records",
					Handler: stats.RecordStatHandler(serverCtx),
				},
			}...,
		),
		rest.WithPrefix("/api/v1"),
	)

	// GP-402 analytics (F24): S2S event ingestion endpoint (strict X-Internal-Token comparison,
	// empty token fail-closed; /internal/* not exposed via the gateway)
	server.AddRoutes(
		[]rest.Route{
			{
				Method:  http.MethodPost,
				Path:    "/internal/events",
				Handler: analytics.IngestEventsHandler(serverCtx),
			},
		},
	)

	// GP-402 analytics queries: funnel/retention/activity effect/reconciliation, login +
	// Analytics.AdminUserIds allowlist double gate (all blocked when the allowlist is empty)
	server.AddRoutes(
		rest.WithMiddlewares(
			[]rest.Middleware{serverCtx.Auth},
			[]rest.Route{
				{
					Method:  http.MethodGet,
					Path:    "/analytics/overview",
					Handler: analytics.AnalyticsOverviewHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/funnel",
					Handler: analytics.AnalyticsFunnelHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/retention",
					Handler: analytics.AnalyticsRetentionHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/activities/:id/effect",
					Handler: analytics.AnalyticsActivityEffectHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/reconciliation",
					Handler: analytics.AnalyticsReconciliationHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/channels",
					Handler: analytics.AnalyticsChannelEffectHandler(serverCtx),
				},
				// GP-404 partner self-service data (role partner + partner_id row-level isolation)
				{
					Method:  http.MethodGet,
					Path:    "/analytics/partner",
					Handler: analytics.AnalyticsPartnerHandler(serverCtx),
				},
				// GP-404 partner self-service trend/retention (same semantics as the admin panel, row-level isolation only)
				{
					Method:  http.MethodGet,
					Path:    "/analytics/partner/trend",
					Handler: analytics.AnalyticsPartnerTrendHandler(serverCtx),
				},
				{
					Method:  http.MethodGet,
					Path:    "/analytics/partner/retention",
					Handler: analytics.AnalyticsPartnerRetentionHandler(serverCtx),
				},
				// GP-404 partner self-service per-game drill-down detail
				{
					Method:  http.MethodGet,
					Path:    "/analytics/partner/by_game",
					Handler: analytics.AnalyticsPartnerByGameHandler(serverCtx),
				},
			}...,
		),
		rest.WithPrefix("/api/v1"),
	)
}
