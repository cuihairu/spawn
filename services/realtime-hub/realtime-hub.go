// realtime-hub: unified real-time push channel (WebSocket). See docs/realtime-hub.md.
//
// Deliberately uses stdlib net/http instead of go-zero rest: the WS upgrade needs a
// raw Hijack, avoiding the risk of the framework's ResponseWriter wrapper layer.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/tappi/tappi/services/realtime-hub/internal/auth"
	"github.com/tappi/tappi/services/realtime-hub/internal/config"
	"github.com/tappi/tappi/services/realtime-hub/internal/handler"
	"github.com/tappi/tappi/services/realtime-hub/internal/hub"
)

var configFile = flag.String("f", "etc/realtime-hub.yaml", "the config file")

func main() {
	flag.Parse()
	if err := run(*configFile); err != nil {
		fmt.Fprintf(os.Stderr, "realtime-hub exited: %v\n", err)
		os.Exit(1)
	}
}

// app is the fully assembled push channel: hub paired with the HTTP server
// (relay closes with the app lifecycle).
type app struct {
	srv   *http.Server
	relay hub.Relay
}

func (a *app) stop() {
	if a.relay != nil {
		_ = a.relay.Close()
	}
}

// newApp assembles the hub (with an optional Redis cross-instance relay) and the
// HTTP server; a config load or Redis connection failure returns an error —
// no silent half-available instance.
func newApp(configPath string) (*app, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config %s: %w", configPath, err)
	}

	h := hub.New(hub.Options{
		QueueSize:  cfg.SendQueueSize,
		WriteWait:  cfg.WriteTimeout(),
		PingPeriod: cfg.PingInterval(),
	})
	a := &app{}
	if cfg.RedisAddr != "" {
		relay, err := hub.NewRedisRelay(cfg.RedisAddr, cfg.RedisPassword, hub.RedisChannel, h.DeliverLocal)
		if err != nil {
			return nil, fmt.Errorf("redis relay: %w", err)
		}
		a.relay = relay
		h.SetRelay(relay)
	}
	if cfg.PushWebhook != "" {
		h.SetNotifier(hub.NewWebhookNotifier(cfg.PushWebhook, cfg.PushToken))
	}
	a.srv = &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler.NewServer(h, auth.NewVerifier(cfg.JwtSecret), cfg.InternalToken),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return a, nil
}

// run assembles and starts the service; after the server starts it blocks until
// the process exits or errors out. No server-level WriteTimeout is set — WS
// connections are long-lived, so timeout control is handled by the hub's
// ping/write deadlines.
func run(configPath string) error {
	a, err := newApp(configPath)
	if err != nil {
		return err
	}
	defer a.stop()

	ln, err := net.Listen("tcp", a.srv.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", a.srv.Addr, err)
	}
	return a.srv.Serve(ln)
}
