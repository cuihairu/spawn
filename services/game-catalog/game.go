// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/config"
	"github.com/tappi/tappi/services/game-catalog/internal/handler"
	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/openscan"
	"github.com/tappi/tappi/services/game-catalog/internal/promoprune"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

var configFile = flag.String("f", "etc/game-api.yaml", "the config file")

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "game-catalog exited: %v\n", err)
		os.Exit(1)
	}
}

// run wires up and starts the service; a config load failure is returned as an
// error (instead of the former MustLoad panic) so main can exit with a
// non-zero exit code. After the server starts, it blocks until the process exits.
func run() error {
	flag.Parse()

	var c config.Config
	if err := conf.Load(*configFile, &c); err != nil {
		return fmt.Errorf("load config %s: %w", *configFile, err)
	}

	// Render the status codes (404/500) of apiError from the logic layer as real HTTP statuses
	httpx.SetErrorHandlerCtx(logic.ErrorHandler)

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()

	ctx := svc.NewServiceContext(c)
	handler.RegisterHandlers(server, ctx)

	// GP-306 scheduled auto-open: periodic scan (process signal context, same as
	// the payments fulfillment recovery), exits on ctx cancellation.
	scanCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go openscan.NewRunner(ctx, time.Second*time.Duration(c.OpenScan.IntervalSeconds)).Run(scanCtx)

	// GP-402 analytics outbox redelivery: compensating delivery while data-panel is
	// briefly unreachable (persisted locally, the scan resumes after restart),
	// ctx uses the process signal context; NewRelay returns nil and it stays
	// off when DATA_PANEL_URL is not configured.
	if ctx.AnalyticsRelay != nil {
		go ctx.AnalyticsRelay.Run(scanCtx)
	}

	// GP-306/401 business notification outbox redelivery: compensating delivery
	// while community is briefly unreachable (persisted locally, the scan
	// resumes after restart), ctx uses the process signal context; NewRelay
	// returns nil and it stays off when COMMUNITY_URL is not configured.
	if ctx.NotifyRelay != nil {
		go ctx.NotifyRelay.Run(scanCtx)
	}

	// GP-403 channel click archiving: periodically purge expired/over-capacity
	// promo_clicks (purely local DB, no external dependency, always started;
	// PruneOnce is a no-op when retention/maxRows are 0).
	pruner := promoprune.NewPruner(ctx,
		time.Hour*24*time.Duration(c.Promo.PruneRetentionDays),
		c.Promo.PruneMaxRows,
		time.Hour*time.Duration(c.Promo.PruneIntervalHours))
	go pruner.Run(scanCtx)

	fmt.Printf("Starting server at %s:%d...\n", c.Host, c.Port)
	server.Start()
	return nil
}
