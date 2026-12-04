package realtime

import (
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/svc"

	"github.com/zeromicro/go-zero/rest"
)

// RegisterRealtimeTunnelRoutes realtime-hub WS tunnel routes. Registration is skipped when
// BaseURL is unset (the hub is an optional deployment; the rest of the gateway is unaffected).
func RegisterRealtimeTunnelRoutes(server *rest.Server, serverCtx *svc.ServiceContext) {
	baseURL := serverCtx.Config.Upstreams.RealtimeHub.BaseURL
	if strings.TrimSpace(baseURL) == "" {
		return
	}
	timeout := time.Millisecond * time.Duration(serverCtx.Config.Upstreams.RealtimeHub.Timeout)
	tunnel, err := NewTunnel(baseURL, timeout)
	if err != nil {
		panic(err)
	}
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/ws", Handler: tunnel.Handler()},
	})
}
