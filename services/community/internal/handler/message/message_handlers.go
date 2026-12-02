// Package message hosts the handlers for the five DM endpoints (send/conversation list/thread messages/
// thread read/unread total).
package message

import (
	"net/http"

	"github.com/tappi/tappi/services/community/internal/logic/message"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// SendDirectMessageHandler POST /api/v1/messages (login required)
func SendDirectMessageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SendDirectMessageReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := message.NewSendDirectMessageLogic(r.Context(), svcCtx)
		resp, err := l.SendDirectMessage(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// ListDMConversationsHandler GET /api/v1/messages/conversations (login required)
func ListDMConversationsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := message.NewListDMConversationsLogic(r.Context(), svcCtx)
		resp, err := l.ListDMConversations()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// GetDMThreadHandler GET /api/v1/messages/thread/:peer_id (login required)
func GetDMThreadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DMThreadReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := message.NewGetDMThreadLogic(r.Context(), svcCtx)
		resp, err := l.GetDMThread(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// MarkDMThreadReadHandler POST /api/v1/messages/thread/:peer_id/read (login required)
func MarkDMThreadReadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DMThreadReadReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := message.NewMarkDMThreadReadLogic(r.Context(), svcCtx)
		resp, err := l.MarkDMThreadRead(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// GetDMUnreadCountHandler GET /api/v1/messages/unread-count (login required)
func GetDMUnreadCountHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := message.NewGetDMUnreadCountLogic(r.Context(), svcCtx)
		resp, err := l.GetDMUnreadCount()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
