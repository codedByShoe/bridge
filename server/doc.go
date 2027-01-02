// Package server wraps Go's standard [net/http.Server] with production-safe
// timeout defaults, OS signal handling (SIGINT and SIGTERM), pre-drain signals
// ([DrainDone] and [Config.OnDrain]) for long-lived streams, bounded graceful
// connection draining, and ordered [Config.OnShutdown] cleanup hooks.
//
// # Usage
//
//	srv := server.New(router, server.Config{
//		Addr:            ":8080",
//		Logger:          logger,
//		ShutdownTimeout: 10 * time.Second,
//		OnDrain: []func(){
//			broker.Close,
//		},
//		OnShutdown: []func(context.Context) error{
//			worker.Stop,
//			func(ctx context.Context) error { return db.Close() },
//		},
//	})
//
//	if err := srv.Run(context.Background()); err != nil {
//		logger.Error("server exited with error", "err", err)
//		os.Exit(1)
//	}
package server
