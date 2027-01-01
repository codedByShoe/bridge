// Package middleware provides zero-dependency standard [net/http] middlewares
// built to compose seamlessly with [github.com/codedbyshoe/bridge/httpx] and
// standard Go HTTP servers.
//
// # Configuration Convention
//
// Middlewares with sensible defaults accept an optional variadic config struct
// (0 or 1 value), keeping common setups concise while preserving typed struct
// field autocompletion when customizing behavior:
//
//	r := httpx.New()
//	r.Use(
//		middleware.RequestID(),
//		middleware.RealIP(middleware.RealIPConfig{
//			TrustedProxies: []string{"127.0.0.1/32", "::1/128"},
//		}),
//		middleware.Logger(middleware.LoggerConfig{
//			Logger:    logger,
//			SkipPaths: []string{"/health"},
//		}),
//		middleware.Recover(middleware.RecoverConfig{Logger: logger}),
//		middleware.SecureHeaders(),
//		middleware.CSRF(),
//	)
//
// # Static Assets & Single-Binary SPAs
//
// Pair [StaticHandler] with [httpx.Router.Fallback] to serve embedded static
// assets, prerendered HTML pages, and client-routed Single Page Applications
// from an [embed.FS] while keeping /api/* 404 and 405 responses as structured
// [*httpx.Error] JSON:
//
//	r.Fallback(middleware.StaticHandler(middleware.StaticConfig{
//		FS:   webAssets,
//		Root: "build",
//		SPA:  true,
//	}))
package middleware
