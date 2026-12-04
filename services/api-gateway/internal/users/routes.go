package users

import (
	"net/http"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/proxy"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/zeromicro/go-zero/rest"
)

// RegisterUserProxyRoutes reverse-proxies user-service (BFF phase 1: a single
// entry point for mobile-app).
// Register/login pass the upstream envelope through verbatim (the
// register/login response shapes never drift from user-service), alongside a
// profile lookup. The Bearer token is forwarded as-is and 401s keep their
// upstream semantics (the app redirects to login on 401).
func RegisterUserProxyRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	baseURL := serverCtx.Config.Upstreams.UserService.BaseURL
	timeout := time.Millisecond * time.Duration(serverCtx.Config.Upstreams.UserService.Timeout)
	upstream, err := proxy.NewUpstream(baseURL, timeout)
	if err != nil {
		panic(err)
	}
	h := upstream.Handler()

	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/auth/register", Handler: h},
		{Method: http.MethodPost, Path: "/auth/login", Handler: h},
		{Method: http.MethodGet, Path: "/users/:id", Handler: h},
	})
}
