// Package server wraps Go's standard [net/http.Server] with production-safe
// timeout defaults, OS signal handling (SIGINT and SIGTERM), bounded graceful
// connection draining, and ordered shutdown cleanup hooks.
//
// # Usage
//
//	srv := server.New(router, server.Config{
//		Addr:            ":8080",
//		Logger:          logger,
//		ShutdownTimeout: 10 * time.Second,
//		OnShutdown: []func(context.Context) error{
//			func(ctx context.Context) error { return db.Close() },
//		},
//	})
//
//	if err := srv.Run(context.Background()); err != nil {
//		logger.Error("server exited with error", "err", err)
//		os.Exit(1)
//	}
package server
