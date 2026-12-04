// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/tappi/tappi/services/user-service/internal/config"
	"github.com/tappi/tappi/services/user-service/internal/handler"
	"github.com/tappi/tappi/services/user-service/internal/httperr"
	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/tappi/tappi/services/user-service/middleware"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

var configFile = flag.String("f", "etc/user-api.yaml", "the config file")

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "user-service exited: %v\n", err)
		os.Exit(1)
	}
}

// run assembles and starts the service; config load failures are returned as
// errors (instead of the former MustLoad panic) so main can exit non-zero.
// Once the server starts it blocks until the process exits.
func run() error {
	flag.Parse()

	var c config.Config
	if err := conf.Load(*configFile, &c); err != nil {
		return fmt.Errorf("load config %s: %w", *configFile, err)
	}

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()

	// Error envelope mapping: auth failures and the like reply with an
	// envelope carrying the HTTP status (same as the other services).
	httpx.SetErrorHandlerCtx(httperr.ErrorHandler)

	ctx := svc.NewServiceContext(c)
	handler.RegisterHandlers(server, ctx)

	// Attach the JWT auth middleware.
	server.Use(func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			middleware.AuthMiddleware(ctx)(next).ServeHTTP(w, r)
		}
	})

	// GP-402 analytics outbox relay: compensating delivery when data-panel is
	// briefly unreachable (persisted locally, rescanned across restarts); ctx
	// takes the process signal scope. NewRelay returns nil when DATA_PANEL_URL
	// is unset, in which case nothing starts.
	bgCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if ctx.AnalyticsRelay != nil {
		go ctx.AnalyticsRelay.Run(bgCtx)
	}

	// GP-403 promo attribution outbox relay: compensating resolution when
	// game-catalog is briefly unreachable (persisted locally, rescanned across
	// restarts); ctx takes the process signal scope. NewRelay returns nil when
	// the client is nil, in which case nothing starts.
	if ctx.PromoAttrRelay != nil {
		go ctx.PromoAttrRelay.Run(bgCtx)
	}

	fmt.Printf("Starting server at %s:%d...\n", c.Host, c.Port)
	server.Start()
	return nil
}
