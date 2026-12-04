package logic

// GP-303 returning-player signal ingestion (S2S): courier-adapter reports
// account×game activity facts (game session issued successfully), validated
// and stored server-side. The X-Internal-Token guard lives in the handler
// layer (fail-closed, same as /internal/games/:id/activities).

import (
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// RecordPlayerActivity validates and stores one activity fact.
func RecordPlayerActivity(svcCtx *svc.ServiceContext, l logx.Logger, req *types.InternalPlayerActivityRequest) error {
	accountID := strings.TrimSpace(req.AccountId)
	gameID := strings.TrimSpace(req.GameId)
	if accountID == "" {
		return newAPIError(http.StatusBadRequest, "account_id is required")
	}
	if gameID == "" {
		return newAPIError(http.StatusBadRequest, "game_id is required")
	}
	activeAt := strings.TrimSpace(req.ActiveAt)
	if activeAt == "" {
		activeAt = time.Now().UTC().Format(time.RFC3339Nano)
	} else if t, err := time.Parse(time.RFC3339, activeAt); err != nil {
		return newAPIError(http.StatusBadRequest, "active_at must be RFC3339")
	} else {
		// Normalize to UTC RFC3339Nano (stored in that fixed format, so
		// string comparison equals time comparison).
		activeAt = t.UTC().Format(time.RFC3339Nano)
	}
	if err := svcCtx.ActivityPlayer.RecordActivity(accountID, gameID, activeAt); err != nil {
		l.Errorf("record player activity account=%s game=%s failed: %v", accountID, gameID, err)
		return newAPIError(http.StatusInternalServerError, "failed to record activity fact")
	}
	return nil
}
