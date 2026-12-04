// Package analytics hosts the GP-402 analytics endpoint handlers: S2S ingestion
// (/internal/events) and admin queries (funnel/retention/activity effect/reconciliation).
package analytics

import (
	"net/http"

	alogic "github.com/tappi/tappi/services/data-panel/internal/logic/analytics"
	"github.com/tappi/tappi/services/data-panel/internal/svc"
	"github.com/tappi/tappi/services/data-panel/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// IngestEventsHandler POST /internal/events (S2S: strict X-Internal-Token comparison)
func IngestEventsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := alogic.CheckInternalToken(svcCtx, r.Header.Get("X-Internal-Token")); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		var req types.IngestAnalyticsReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewIngestLogic(r.Context(), svcCtx)
		resp, err := l.Ingest(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsOverviewHandler GET /api/v1/analytics/overview (allowlist admins)
func AnalyticsOverviewHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsOverviewReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewOverviewLogic(r.Context(), svcCtx)
		resp, err := l.Overview(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsFunnelHandler GET /api/v1/analytics/funnel (allowlist admins)
func AnalyticsFunnelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsFunnelReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewFunnelLogic(r.Context(), svcCtx)
		resp, err := l.Funnel(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsRetentionHandler GET /api/v1/analytics/retention (allowlist admins)
func AnalyticsRetentionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsRetentionReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewRetentionLogic(r.Context(), svcCtx)
		resp, err := l.Retention(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsActivityEffectHandler GET /api/v1/analytics/activities/:id/effect (allowlist admins)
func AnalyticsActivityEffectHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsActivityReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewActivityEffectLogic(r.Context(), svcCtx)
		resp, err := l.Effect(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsReconciliationHandler GET /api/v1/analytics/reconciliation (allowlist admins)
func AnalyticsReconciliationHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsReconciliationReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewReconciliationLogic(r.Context(), svcCtx)
		resp, err := l.Reconcile(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsChannelEffectHandler GET /api/v1/analytics/channels (allowlist admins):
// channel effect (F22/GP-403), aggregating registrations and paid amount by channel identifier.
func AnalyticsChannelEffectHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsChannelEffectReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewChannelEffectLogic(r.Context(), svcCtx)
		resp, err := l.Query(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsPartnerHandler GET /api/v1/analytics/partner: partner self-service data
// (GP-404 F12, role partner + partner_id row-level isolation)
func AnalyticsPartnerHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsPartnerReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewPartnerLogic(r.Context(), svcCtx)
		resp, err := l.Query(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsPartnerTrendHandler GET /api/v1/analytics/partner/trend: partner
// self-service daily/weekly trend (GP-404, role partner + partner_id row-level isolation)
func AnalyticsPartnerTrendHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsPartnerTrendReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewPartnerLogic(r.Context(), svcCtx)
		resp, err := l.Trend(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsPartnerRetentionHandler GET /api/v1/analytics/partner/retention:
// partner self-service retention (GP-404, role partner + partner_id row-level isolation, same semantics as admin panel)
func AnalyticsPartnerRetentionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsPartnerRetentionReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewPartnerLogic(r.Context(), svcCtx)
		resp, err := l.Retention(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// AnalyticsPartnerByGameHandler GET /api/v1/analytics/partner/by_game:
// partner self-service per-game drill-down detail (GP-404, role partner + partner_id row-level isolation)
func AnalyticsPartnerByGameHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AnalyticsPartnerByGameReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := alogic.NewPartnerLogic(r.Context(), svcCtx)
		resp, err := l.ByGame(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
