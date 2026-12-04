package community

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

func RegisterCommunityProxyRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	baseURL := serverCtx.Config.Upstreams.Community.BaseURL
	timeout := time.Millisecond * time.Duration(serverCtx.Config.Upstreams.Community.Timeout)
	upstream, err := proxy.NewUpstream(baseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/api/v1/topics", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/topics/:id", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/topics", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/topics/following", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/topics/:topic_id/follow", Handler: h},
		{Method: http.MethodDelete, Path: "/api/v1/topics/:topic_id/follow", Handler: h},

		{Method: http.MethodGet, Path: "/api/v1/posts", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/posts/:id", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/posts/hot", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/posts/search", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/posts/followed", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/posts", Handler: h},
		{Method: http.MethodPut, Path: "/api/v1/posts/:id", Handler: h},
		{Method: http.MethodDelete, Path: "/api/v1/posts/:id", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/posts/:id/like", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/posts/:id/share", Handler: h},
		// GP-307 official announcements: public read entry + pinned ops slot (admin semantics live in community)
		{Method: http.MethodGet, Path: "/api/v1/announcements", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/posts/:id/pin", Handler: h},

		// Post comments (M3 web parity backfill): post/delete login semantics are enforced by community,
		// the list is public; deletion hangs off the post as a sub-resource (/api/v1/comments/:id already belongs to content-service).
		{Method: http.MethodGet, Path: "/api/v1/posts/:id/comments", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/posts/:id/comments", Handler: h},
		{Method: http.MethodDelete, Path: "/api/v1/posts/:id/comments/:cid", Handler: h},

		{Method: http.MethodGet, Path: "/api/v1/users/following", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/users/likes", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/users/:user_id/follow", Handler: h},
		{Method: http.MethodDelete, Path: "/api/v1/users/:user_id/follow", Handler: h},

		// In-app notifications (login semantics enforced by community)
		{Method: http.MethodGet, Path: "/api/v1/notifications", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/notifications/unread-count", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/notifications/read-all", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/notifications/:id/read", Handler: h},

		// In-app direct messages (login semantics enforced by community)
		{Method: http.MethodPost, Path: "/api/v1/messages", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/messages/conversations", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/messages/thread/:peer_id", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/messages/thread/:peer_id/read", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/messages/unread-count", Handler: h},

		// Content moderation: user reports + admin queue view/handle (login and admin semantics enforced by community)
		{Method: http.MethodPost, Path: "/api/v1/posts/:id/report", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/moderation/reports", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/moderation/reports/:id/handle", Handler: h},

		// DESIGN-001 design breakdowns: categories/list/detail/comment list are public reads; publish/edit/
		// feature/comment write endpoints enforce login and admin semantics in community
		{Method: http.MethodGet, Path: "/api/v1/design/categories", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/design/breakdowns", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/design/breakdowns/:id", Handler: h},
		{Method: http.MethodGet, Path: "/api/v1/design/breakdowns/:id/comments", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/design/breakdowns", Handler: h},
		{Method: http.MethodPut, Path: "/api/v1/design/breakdowns/:id", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/design/breakdowns/:id/feature", Handler: h},
		{Method: http.MethodPost, Path: "/api/v1/design/breakdowns/:id/comments", Handler: h},
		{Method: http.MethodDelete, Path: "/api/v1/design/breakdowns/:id/comments/:cid", Handler: h},
	})
}
