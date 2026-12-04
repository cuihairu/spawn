package handler

// GP-403 single-tier channel promo handlers (F22): channel registration/change
// history (admin side), promo link landing resolution and channel package
// download tracking (public/player side), and S2S attribution resolution
// (user-service calls back with click_id on registration; X-Internal-Token
// guard, not exposed through the gateway).

import (
	"encoding/json"
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// ---- Admin side: channel registration and change history ----

func CreatePromoChannelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreatePromoChannelRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.CreatePromoChannel(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

func ListPromoChannelsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PromoChannelListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		items, err := l.ListPromoChannels(req.Limit, req.Offset)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, types.PromoChannelListResponse{
			Items: items, Total: len(items),
		})
	}
}

func UpdatePromoChannelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdatePromoChannelRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.UpdatePromoChannel(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

func SetPromoChannelStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SetPromoChannelStatusRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.SetPromoChannelStatus(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// PromoChannelStatsHandler GET /admin/promo/channels/:code/stats: channel
// package / channel effectiveness counters (clicks/downloads/attribution).
func PromoChannelStatsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ChannelStatsRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.ChannelStats(req.Code, req.From, req.To)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// ---- Public/player side: promo link landing and channel package download ----

// ResolvePromoLinkHandler GET /promo/resolve?channel=&click_id=&game_id=:
// a promo link landing records one click (the attribution window start point);
// public and login-free (landing pages may open before login). Invalid or
// disabled channels return 404.
func ResolvePromoLinkHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ResolvePromoLinkRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.ResolvePromoLink(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// PromoDownloadClickHandler POST /promo/download-click?channel=&game_id=:
// channel package download tracking (channel package tracking counter).
// An invalid channel does not block the request; it is simply not counted.
func PromoDownloadClickHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PromoDownloadClickRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		logic.NewPromoLogic(r.Context(), svcCtx).RecordDownloadClick(&req)
		httpx.OkJsonCtx(r.Context(), w, types.PromoDownloadClickResponse{})
	}
}

// ---- S2S: attribution resolution (user-service callback on registration) ----

// InternalResolveClickHandler POST /internal/promo/clicks/:clickId/resolve:
// X-Internal-Token is validated before body parsing; an unconfigured token
// always returns 403 (fail-closed). Returns the click's channel and whether it
// falls inside the attribution window (window decision lives in the model layer).
func InternalResolveClickHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.Config.Internal.Token == "" ||
			r.Header.Get("X-Internal-Token") != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":403,"message":"forbidden"}`))
			return
		}
		var req types.ResolveClickRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		l := logic.NewPromoLogic(r.Context(), svcCtx)
		resp, err := l.ResolveClick(req.ClickId, req.RegisteredAt, req.UserID)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}
