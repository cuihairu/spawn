package handler

// GP-306 internal notification endpoints (S2S, not exposed via the gateway): business sides (game-catalog server launches/versions,
// promotions campaigns) fan out in-app notifications and push them remotely via realtime-hub. Reuses the existing
// notification system (notifications table + Realtime publish port); no new storage.
//
// Security boundary: X-Internal-Token is validated before body parsing; an unconfigured token always yields 403
// (deny by default, same fail-closed model as realtime-hub /internal/*).

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"
)

type internalNotificationReq struct {
	UserIds   []int64 `json:"user_ids"`
	Type      string  `json:"type"`
	TargetId  int64   `json:"target_id"`
	Content   string  `json:"content"`
	ActorId   int64   `json:"actor_id"`
	ActorName string  `json:"actor_name"`
}

type internalNotificationResp struct {
	Created int `json:"created"`
}

// InternalNotificationsHandler POST /internal/notifications: fans out
// in-app notifications per user_ids (persisted one by one; a single failure does not block the rest), then remotely pushes one
// frame via realtime-hub (fire-and-forget; clients treat re-fetching the unread count as source of truth).
func InternalNotificationsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.Config.Internal.Token == "" || r.Header.Get("X-Internal-Token") != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":403,"message":"forbidden"}`))
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":400,"message":"invalid body"}`))
			return
		}
		var req internalNotificationReq
		if err := json.Unmarshal(raw, &req); err != nil || len(req.UserIds) == 0 ||
			req.Type == "" || req.Content == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":400,"message":"user_ids/type/content required"}`))
			return
		}
		now := time.Now().UTC().Format(time.RFC3339)
		created := 0
		notified := make([]int64, 0, len(req.UserIds))
		for _, uid := range req.UserIds {
			if uid <= 0 {
				continue
			}
			notif := &types.Notification{
				UserId: uid, ActorId: req.ActorId, ActorName: req.ActorName,
				Type: req.Type, TargetId: req.TargetId, Content: req.Content,
				CreatedAt: now,
			}
			if err := svcCtx.NotificationRepo.Create(notif); err != nil {
				// a single failure only counts as skipped (a later trigger replay can backfill; fan-out is not blocked)
				continue
			}
			created++
			notified = append(notified, uid)
		}
		if created > 0 {
			// push one frame remotely (GP-306 acceptance: only push to users actually persisted; failures are logged only)
			svcCtx.Realtime.Publish("notification", notified, map[string]any{
				"type": req.Type, "target_id": req.TargetId, "content": req.Content,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(internalNotificationResp{Created: created})
	}
}
