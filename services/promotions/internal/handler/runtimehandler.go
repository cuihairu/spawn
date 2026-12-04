package handler

// GP-301 activity snapshot runtime consumption (player-side / game-server-side
// reads): the config domain was write-only before, leaving no read surface once
// ops publish. The player side is a public read that returns only the
// all-audience display summary (budgets are never sent); the game-server side
// returns the full snapshot over S2S (with audience/targeting details, consumed
// per the caller's player context).

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/logic"
	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// ListPlayerActivitiesHandler is the player-side activity list (public read):
// published + within the current window + all-audience; targeted activities do
// not appear (fail-closed, no targeting surface leaked).
func ListPlayerActivitiesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RuntimeGamePathRequest
		if err := httpx.ParsePath(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		items := logic.ListRuntimeActivities(svcCtx, logx.WithContext(r.Context()), req.GameId, time.Now())
		httpx.OkJsonCtx(r.Context(), w, types.RuntimeActivityListResponse{Items: items})
	}
}

// InternalListActivitiesHandler is the game-server activity snapshot (S2S-only,
// never routed through the gateway): X-Internal-Token is compared strictly
// before parsing; an unset token always yields 403 (fail-closed).
func InternalListActivitiesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Internal-Token")
		if svcCtx.Config.Internal.Token == "" || token != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"internal activity read disabled"}`))
			return
		}
		var req types.RuntimeGamePathRequest
		if err := httpx.ParsePath(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		items := logic.ListRuntimeSnapshots(svcCtx, logx.WithContext(r.Context()), req.GameId, time.Now())
		httpx.OkJsonCtx(r.Context(), w, types.RuntimeSnapshotListResponse{Items: items})
	}
}

// InternalPlayerActivityHandler receives GP-303 returning-user source reports
// (S2S-only, never routed through the gateway): courier-adapter reports the
// account x game activity fact after a game session is issued. X-Internal-Token
// is compared strictly before parsing; an unset token always yields 403
// (fail-closed, same as the activity snapshot).
func InternalPlayerActivityHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Internal-Token")
		if svcCtx.Config.Internal.Token == "" || token != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"internal player activity disabled"}`))
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, fmt.Errorf("read player activity report: %w", err))
			return
		}
		var req types.InternalPlayerActivityRequest
		if err := json.Unmarshal(body, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, fmt.Errorf("decode player activity report"))
			return
		}
		if err := logic.RecordPlayerActivity(svcCtx, logx.WithContext(r.Context()), &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, map[string]any{"recorded": true})
	}
}
