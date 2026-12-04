package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/tappi/tappi/services/user-service-rpc/internal/config"
	"github.com/tappi/tappi/services/user-service-rpc/internal/server"
	"github.com/tappi/tappi/services/user-service-rpc/internal/svc"
	"github.com/tappi/tappi/services/user-service-rpc/user"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/service"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

var configFile = flag.String("f", "etc/user.yaml", "the config file")

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "user-service-rpc exited: %v\n", err)
		os.Exit(1)
	}
}

// run assembles and starts the zRPC server; a config load failure is returned
// as an error (replacing the previous MustLoad panic) so main can exit with a
// non-zero code, consistent with the main->run pattern of the other services.
// It blocks once the server has started, until the process exits.
func run() error {
	flag.Parse()

	var c config.Config
	if err := conf.Load(*configFile, &c); err != nil {
		return fmt.Errorf("load config %s: %w", *configFile, err)
	}
	ctx := svc.NewServiceContext(c)

	s := zrpc.MustNewServer(c.RpcServerConf, func(grpcServer *grpc.Server) {
		user.RegisterUserServer(grpcServer, server.NewUserServer(ctx))

		if c.Mode == service.DevMode || c.Mode == service.TestMode {
			reflection.Register(grpcServer)
		}
	})
	defer s.Stop()

	fmt.Printf("Starting rpc server at %s...\n", c.ListenOn)
	s.Start()
	return nil
}
