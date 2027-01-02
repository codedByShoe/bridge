---
slug: typescript-codegen
title: TypeScript Codegen
section: The Basics
package: tsgen
order: 12
description: Generate zero-dependency TypeScript interfaces and a typed fetch client directly from httpx.Router metadata.
---

## Zero-Drift Frontend Contracts

Keeping backend Go structs and frontend TypeScript interfaces synchronized by hand is one of the fastest ways for full-stack applications—and AI coding agents—to drift out of alignment. Traditional OpenAPI pipelines solve this at a steep cost: extra struct annotations, intermediate YAML build artifacts, Java or Node codegen CLIs, and bulky generated runtime SDKs.

Because `httpx.Router` already precompiles full route reflection metadata (`r.Routes()`) at startup, `github.com/codedbyshoe/bridge/tsgen` treats your router as the single source of truth for the API boundary: it walks every registered route, recursively discovers every Go domain model, nested struct, generic container, and enum reachable through your route inputs and outputs, and emits both the **end-to-end TypeScript types** and a **typed `fetch` client** with zero external dependencies—while ensuring internal-only Go structs never leak to the frontend.

## Generating `api.gen.ts`

Pass the same `*httpx.Router` created with `httpx.New()` (with your routes registered on it) directly to `tsgen.WriteFile`:

```go title="Generating TypeScript from httpx.Router"
package main

import (
	"log"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/tsgen"
)

func main() {
	r := httpx.New()

	api := r.Group("/api/v1")
	api.Get("/users", listUsers)
	api.Get("/users/{id}", getUser)
	api.Post("/users", createUser)

	if err := tsgen.WriteFile("web/src/lib/api.gen.ts", r); err != nil {
		log.Fatal(err)
	}
}
```

In a real application, you typically put your `r := httpx.New()` creation and route registrations inside one shared function in your project (for example, `routes.New()`), so both `cmd/server/main.go` and a tiny `cmd/tsgen/main.go` command reuse that exact same `*httpx.Router`—there is only ever one `httpx.Router`, and no router mounting is needed.

Run it with `go run ./cmd/tsgen` (or wire a `//go:generate go run ./cmd/tsgen` directive). Because route registration doesn't open database sockets or bind TCP ports, generation finishes in milliseconds.

> [!TIP]
> Give each route a crisp method name on the generated TypeScript client with `httpx.WithOperationID`:
> ```go
> api.Get("/users/{id}", getUser, httpx.WithOperationID("getUser"))
> ```
> When omitted, `httpx` derives an operation ID automatically from your Go handler function name (for example, `getUser`) or the HTTP method + path (`getApiV1UsersById`) for anonymous closures. If two routes resolve to the same `OperationID`, `tsgen.Generate` returns an explicit error so collisions never silently overwrite a client method.

## Go to TypeScript Type Mapping

`tsgen` mirrors `encoding/json/v2` serialization semantics so the generated TypeScript types match the exact JSON bytes on the wire:

| Go Type / Tag | Generated TypeScript | Notes |
| :--- | :--- | :--- |
| `string` | `string` | Standard UTF-8 string |
| `bool` | `boolean` | `true` or `false` |
| `int*`, `uint*`, `float*` | `number` | Or `string` when tagged `json:",string"` |
| `time.Time` | `string` | RFC 3339 timestamp (or formatted via `json:",format:..."`) |
| `[]T` | `T[]` | Non-nullable array (`encoding/json/v2` marshals `nil` slices as `[]`) |
| `*T` | `T \| null` | Nullable pointer value |
| `Field T` + `json:",omitzero"` | `field?: T` | Optional property omitted when zero |
| `Field *T` + `json:",omitzero"` | `field?: T \| null` | Both optional and nullable |
| `httpx.Patch[T]` | `field?: T \| null` | Tri-state `PATCH` field (`undefined` omitted, `null`, or `T`) |
| `map[string]V` | `Record<string, V>` | Or `Partial<Record<K, V>>` for typed string-union keys |
| `Page[User]` (generic struct) | `export interface PageUser` | Deterministic identifier derived from type arguments |
| `[]byte` / `io.Reader` response `Body` | `Promise<ArrayBuffer>` | Raw binary download via `res.arrayBuffer()` |
| `string` response `Body` | `Promise<string>` | Plain-text response via `res.text()` |
| `httpx.Empty` / `204 No Content` | `Promise<void>` | Resolves `void` once response succeeds |

### String Union Enums with `tsgen.TSType`

Go doesn't have sum-type enums, so typed string constants (`type Role string`) ordinarily widen to `string` in TypeScript. Implement the single-method `tsgen.TSType` interface on any Go type to emit a first-class TypeScript type alias:

```go title="internal/users/model.go"
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

func (Role) TSType() string {
	return `"admin" | "member" | "viewer"`
}
```

`tsgen` emits `export type Role = "admin" | "member" | "viewer";` once and references `Role` across every request body, optional pointer field (`*Role` -> `Role | null`), slice (`[]*Role` -> `(Role | null)[]`), query filter (`*Role` -> `role?: Role`), and response interface that uses it (supporting both value-receiver `func (Role) TSType()` and pointer-receiver `func (*Role) TSType()` methods).

For third-party types you don't own (such as a UUID struct from another package), pass `TypeMappings` in `tsgen.Config`:

```go title="Custom Type Overrides"
err := tsgen.WriteFile("web/src/lib/api.gen.ts", router, tsgen.Config{
	ClientName: "createApiClient",
	TypeMappings: map[reflect.Type]string{
		reflect.TypeFor[uuid.UUID](): "string",
	},
})
```

## Generated Client Signatures

`createApiClient` produces predictable, ergonomic method signatures tailored to each endpoint's parameters (`path`, `query`, `header`) and `Body`:

- **No params, no body**: `checkHealth(init?: RequestInit)`
- **All-optional params (`query`/`header` with defaults or pointers), no body**: `listUsers(params?: ListUsersParams, init?: RequestInit)` — callable as `api.listUsers()` or `api.listUsers({ page: 2 })`!
- **Required params (`path:"id"` or `required:"true"`), no body**: `getUser(params: GetUserParams, init?: RequestInit)`
- **No params, JSON body**: `createSession(body: CreateSessionRequest, init?: RequestInit)`
- **Params + required JSON body**: `updateUser(params: UpdateUserParams, body: UpdateUserRequest, init?: RequestInit)`
- **All-optional params + optional `*Body`**: `updateSettings(params?: UpdateSettingsParams, body?: UpdateSettingsRequest | null, init?: RequestInit)`

Path segments are automatically URI-encoded with `encodeURIComponent`, multi-segment wildcards (`{filepath...}`) encode each segment while preserving `/` separators, and `nil`/`undefined` query or header values are omitted cleanly.

## Using the Client in SvelteKit (Dynamic Headers & CSRF)

Because `createApiClient` accepts `{ fetch, baseUrl, headers, csrfCookie, csrfHeader }`, it works seamlessly inside SvelteKit's universal `+page.ts` `load({ fetch })` functions as well as interactive Svelte 5 event handlers:

- **`headers`**: Accepts either static `HeadersInit` or a per-request function `() => HeadersInit | undefined` (useful for dynamic bearer tokens or active workspace headers).
- **`csrfCookie`**: When paired with `middleware.CSRF(middleware.CSRFConfig{CookieName: "csrf_token"})`, passing `createApiClient({ csrfCookie: "csrf_token" })` automatically reads the browser cookie and attaches `X-CSRF-Token` (customizable via `csrfHeader`) on unsafe requests (`POST`, `PUT`, `PATCH`, `DELETE`) without requiring a custom `fetch` wrapper.

```ts title="web/src/routes/users/+page.ts"
import { createApiClient } from '$lib/api.gen';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, url }) => {
	const api = createApiClient({ fetch });
	const page = Number(url.searchParams.get('page') ?? '1');

	const users = await api.listUsers({ page, per_page: 25 });
	return { users };
};
```

## Handling `ApiError` & Field Validation Errors

Whenever an endpoint returns a non-2xx response, the generated client parses the `*httpx.Error` (`application/problem+json`) response body and throws a typed `ApiError` containing `status`, `title`, `detail`, and `errors: FieldError[]` (`{ location, message }`):

```svelte title="web/src/routes/users/new/+page.svelte"
<script lang="ts">
	import { createApiClient, ApiError } from '$lib/api.gen';

	const api = createApiClient();

	let email = $state('');
	let name = $state('');
	let fieldErrors = $state<Record<string, string>>({});
	let bannerError = $state('');

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		fieldErrors = {};
		bannerError = '';

		try {
			await api.createUser({ email, name });
		} catch (err) {
			if (err instanceof ApiError) {
				bannerError = err.detail ?? err.title;
				for (const fe of err.errors) {
					fieldErrors[fe.location] = fe.message;
				}
				return;
			}
			throw err;
		}
	}
</script>

<form onsubmit={handleSubmit}>
	{#if bannerError}
		<p class="error-banner">{bannerError}</p>
	{/if}

	<label>
		Email
		<input type="email" bind:value={email} />
		{#if fieldErrors['body.email']}
			<span class="field-error">{fieldErrors['body.email']}</span>
		{/if}
	</label>

	<label>
		Name
		<input type="text" bind:value={name} />
		{#if fieldErrors['body.name']}
			<span class="field-error">{fieldErrors['body.name']}</span>
		{/if}
	</label>

	<button type="submit">Create User</button>
</form>
```

Because `httpx.Validator` emits deterministic locations like `"body.email"` and `"query.page"`, your Svelte 5 forms map server-side validation failures directly onto form inputs with zero guesswork.
