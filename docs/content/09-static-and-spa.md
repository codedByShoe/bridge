---
slug: static-and-spa
title: Static Assets & SPA Serving
section: The Basics
package: middleware
order: 9
description: Embed static directories, prerendered SEO HTML pages, and SvelteKit Single Page Applications into a single Go binary.
---

## Single-Binary Frontend Serving

One of `bridge`'s core priorities is packaging your Go API and compiled frontend into **one self-contained executable** using Go's standard `embed.FS`.

Serving a modern frontend alongside a JSON API involves four subtle requirements that naive `http.FileServer` setups get wrong:

1. **API Precedence & `405` Preservation**: Registered API routes (`/api/v1/...`, `/health`)—including `405 Method Not Allowed` responses when a client calls an API endpoint with the wrong HTTP verb—must never be swallowed by a `GET` catch-all route.
2. **Hashed Asset Caching vs. Fresh HTML**: Bundled assets under `/_app/immutable/` or `/assets/` should be cached forever (`immutable`), while `.html` entrypoints must use `no-cache` so newly deployed releases take effect immediately.
3. **Prerendered Clean URLs**: Static SEO pages generated at build time (such as SvelteKit's `export const prerender = true` producing `pricing.html` or `docs/index.html`) should resolve cleanly at `/pricing` and `/docs`.
4. **Safe SPA Fallback**: Extensionless client routes like `/dashboard/settings` should serve the SPA shell (`200.html` or `index.html`), while missing `.js` or `.css` chunks and unknown `/api/*` endpoints must still return `404` errors—never HTML disguised as JavaScript or JSON.

`httpx.Router.Fallback` paired with `middleware.StaticHandler` handles all four out of the box.

## Mounting an Embedded Frontend (`r.Fallback`)

Embed your compiled frontend build directory with `//go:embed` and register `middleware.StaticHandler` on `r.Fallback(...)`:

```go title="cmd/app/main.go"
package main

import (
	"embed"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/middleware"
)

//go:embed all:web/build
var webAssets embed.FS

func newRouter() *httpx.Router {
	r := httpx.New()
	r.Use(
		middleware.RequestID(),
		middleware.Logger(),
		middleware.Recover(),
	)

	// 1. Register typed JSON API routes
	api := r.Group("/api/v1")
	api.Get("/users/{id}", getUser)
	api.Post("/users", createUser)

	// 2. Mount embedded SvelteKit static + SPA build as the catch-all fallback
	r.Fallback(middleware.StaticHandler(middleware.StaticConfig{
		FS:   webAssets,
		Root: "web/build",
		SPA:  true,
	}))

	return r
}
```

> [!IMPORTANT]
> Because `r.Fallback(...)` executes inside `httpx.Router` *after* `ServeMux` checks for matched routes and `405 Method Not Allowed` verbs, route registration order does not matter—and sending `GET /api/v1/users` to a `POST`-only endpoint still returns an accurate `405` `*httpx.Error` JSON response with `Allow: POST`.

## How Requests Are Resolved

When a `GET` or `HEAD` request reaches `StaticHandler` (or `Static`), it evaluates paths in the following order:

1. **Excluded Prefixes (`ExcludePrefixes`)**: Defaults to `[]string{"/api"}` using segment-boundary matching—so `/api` and `/api/v1/unknown` return a `404 Not Found` `*httpx.Error` JSON response, while a frontend UI page named `/api-keys` still renders your SPA shell cleanly.
2. **Exact File or Directory Index**: Looks up the cleaned path inside `Root`. Directories serve `Index` (`"index.html"`) if present and **never** expose directory listings.
3. **Prerendered Clean URLs**: Unless `DisableCleanURLs` is set, an extensionless path like `/pricing` automatically resolves `pricing.html` if present in `FS`.
4. **SPA Shell Fallback**: When `SPA: true` and the path has no non-HTML file extension, `Static` serves `Fallback`—auto-detecting SvelteKit's `"200.html"` first and falling back to `"index.html"`. Missing static assets with extensions (such as `/_app/immutable/deleted.js` or `/logo.png`) still return `404` so browsers never attempt to parse an HTML page as a JavaScript module.

## `StaticConfig` Reference

| Field | Default | Description |
| :--- | :--- | :--- |
| `FS` | *(Required)* | Any `fs.FS` (`embed.FS`, `os.DirFS`, `fstest.MapFS`). |
| `Root` | `""` | Subdirectory within `FS` (e.g. `"web/build"` or `"dist"`), opened once at startup. |
| `Prefix` | `""` | Optional URL prefix stripped before file lookup (e.g. `"/public"`). |
| `Index` | `"index.html"` | Filename served for directory roots (`"/"`, `"/docs"`). |
| `SPA` | `false` | Enables client-router HTML shell fallback for unmatched navigation paths. |
| `Fallback` | Auto (`"200.html"` or `Index`) | SPA fallback file inside `Root`. |
| `DisableCleanURLs` | `false` | Disables resolving `/page` to `page.html`. |
| `ImmutablePrefixes` | `["/_app/immutable/", "/assets/"]` | URL prefixes served with `Cache-Control: public, max-age=31536000, immutable`. |
| `MaxAge` | `0` | Sets `Cache-Control: public, max-age=<seconds>` on non-immutable, non-HTML files. |
| `ExcludePrefixes` | `["/api"]` | Segment prefixes excluded from static and SPA fallback handling. |

## Using `Static` as Prefix Middleware

If you simply want to serve a static assets directory at a URL prefix (without SPA fallback) and pass unmatched requests downstream, use `middleware.Static(...)`:

```go title="Serving a /public Asset Folder"
r.Use(middleware.Static(middleware.StaticConfig{
	FS:     os.DirFS("./public"),
	Prefix: "/public",
	MaxAge: time.Hour,
}))
```
