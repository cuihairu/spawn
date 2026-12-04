package handler

import (
	"net/http"

	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

// LatestVersionHandler GP-105 publicly reads the game's currently published
// version metadata; the client uses it to decide between a platform-controlled
// download and a store link (F08). Readable anonymously (same as game detail).
func LatestVersionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		gameId := pathvar.Vars(r)["id"]
		resp, err := logic.NewLatestVersionLogic(withClientIP(r), svcCtx).Latest(gameId)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
