// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/tappi/tappi/services/api-gateway/internal/adapter"
	"github.com/tappi/tappi/services/api-gateway/internal/community"
	"github.com/tappi/tappi/services/api-gateway/internal/config"
	"github.com/tappi/tappi/services/api-gateway/internal/content"
	"github.com/tappi/tappi/services/api-gateway/internal/datapanel"
	"github.com/tappi/tappi/services/api-gateway/internal/games"
	"github.com/tappi/tappi/services/api-gateway/internal/handler"
	"github.com/tappi/tappi/services/api-gateway/internal/payments"
	"github.com/tappi/tappi/services/api-gateway/internal/promotions"
	"github.com/tappi/tappi/services/api-gateway/internal/realtime"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/tappi/tappi/services/api-gateway/internal/users"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
)

var configFile = flag.String("f", "etc/gateway-api.yaml", "the config file")

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "gateway exited: %v\n", err)
		os.Exit(1)
	}
}

// run assembles and starts the gateway; a config load failure is returned as
// an error (replacing the former MustLoad panic) so main can exit non-zero.
// The server blocks until the process exits after startup.
func run() error {
	flag.Parse()

	var c config.Config
	if err := conf.Load(*configFile, &c); err != nil {
		return fmt.Errorf("load config %s: %w", *configFile, err)
	}

	server := rest.MustNewServer(c.RestConf, rest.WithCors("*"))
	defer server.Stop()

	ctx := svc.NewServiceContext(c)
	handler.RegisterHandlers(server, ctx)
	content.RegisterContentProxyRoutes(server, ctx)
	community.RegisterCommunityProxyRoutes(server, ctx)
	users.RegisterUserProxyRoutes(server, ctx)
	games.RegisterGameProxyRoutes(server, ctx)
	datapanel.RegisterDataPanelProxyRoutes(server, ctx)
	adapter.RegisterCourierAdapterRoutes(server, ctx)
	payments.RegisterPaymentsRoutes(server, ctx)
	promotions.RegisterPromotionsRoutes(server, ctx)
	realtime.RegisterRealtimeTunnelRoutes(server, ctx)

	fmt.Printf("Starting server at %s:%d...\n", c.Host, c.Port)
	server.Start()
	return nil
}
