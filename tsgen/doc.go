// Package tsgen generates zero-dependency, end-to-end TypeScript model
// interfaces and a typed fetch API client directly from an
// [github.com/codedbyshoe/bridge/httpx.Router].
//
// # How It Works
//
// Rather than requiring you to manually register Go structs or maintain an
// intermediate OpenAPI schema, tsgen treats your [httpx.Router] as the single
// source of truth for frontend-to-backend communication.
//
// Calling [Generate], [Write], or [WriteFile] walks every typed route
// registered on the router, inspects each route's input and output structs, and
// recursively discovers every Go domain model, nested struct, embedded struct,
// generic container (such as Page[User]), and [TSType] enum reachable across
// your API boundary:
//
//	r := httpx.New()
//	r.Get("/api/v1/users", listUsers)
//	r.Post("/api/v1/users", createUser)
//
//	if err := tsgen.WriteFile("web/src/lib/api.gen.ts", r); err != nil {
//		log.Fatal(err)
//	}
//
// Only types that actually cross an HTTP route are emitted—internal-only
// structs and `json:"-"` fields never leak into the frontend bundle.
//
// # Generated Output
//
// The generated TypeScript module exports:
//
//   - TypeScript interfaces and type aliases for every Go model, request
//     payload, query/path/header parameter set, and response body used by your
//     routes (honoring encoding/json/v2 tags such as omitzero, non-nullable
//     T[] slices, and tri-state [httpx.Patch] fields as optional T | null)
//   - [ApiError] and [FieldError] matching [*httpx.Error] validation and HTTP
//     error responses
//   - createApiClient({ fetch, baseUrl, headers, csrfCookie, csrfHeader })
//     with a typed method per route, compatible with both browser components
//     and SvelteKit universal +page.ts load({ fetch }) functions
package tsgen
