package tsgen_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/tsgen"
)

type UserRole string

func (UserRole) TSType() string {
	return `"admin" | "member" | "viewer"`
}

type CategoryNode struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	ParentID *int64         `json:"parent_id,omitzero"`
	Children []CategoryNode `json:"children"`
}

type Page[T any] struct {
	Items      []T `json:"items"`
	TotalCount int `json:"total_count"`
}

type baseAudit struct {
	CreatedAt time.Time `json:"created_at"`
}

type UserDTO struct {
	baseAudit
	ID     int64    `json:"id"`
	Email  string   `json:"email"`
	Role   UserRole `json:"role"`
	Bio    *string  `json:"bio,omitzero"`
	Tags   []string `json:"tags"`
	Secret string   `json:"-"`
}

type listUsersInput struct {
	httpx.Pagination
	Role *UserRole `query:"role"`
	Tags []string  `query:"tag"`
}

type listUsersOutput struct {
	Body Page[UserDTO]
}

type getUserInput struct {
	ID int64 `path:"id"`
}

type getUserOutput struct {
	Body UserDTO
}

type createUserInput struct {
	InviteToken *string `header:"X-Invite-Token"`
	Body        struct {
		Email string   `json:"email"`
		Role  UserRole `json:"role"`
	}
}

type updateUserInput struct {
	ID   int64 `path:"id"`
	Body *struct {
		Bio *string `json:"bio,omitzero"`
	}
}

type updateSettingsInput struct {
	DryRun *bool `query:"dry_run"`
	Body   *struct {
		Theme string `json:"theme"`
	}
}

type downloadAssetInput struct {
	Filepath string `path:"filepath"`
}

type downloadAssetOutput struct {
	Body []byte
}

type categoryTreeOutput struct {
	Body CategoryNode
}

func buildSampleRouter() *httpx.Router {
	r := httpx.New()

	r.Get("/health", func(ctx context.Context, _ *httpx.Empty) (*struct{ Body string }, error) {
		return nil, nil
	}, httpx.WithOperationID("checkHealth"))

	api := r.Group("/api/v1")
	api.Get("/users", func(ctx context.Context, in *listUsersInput) (*listUsersOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("listUsers"))

	api.Get("/users/{id}", func(ctx context.Context, in *getUserInput) (*getUserOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("getUser"))

	api.Post("/users", func(ctx context.Context, in *createUserInput) (*getUserOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("createUser"))

	api.Patch("/users/{id}", func(ctx context.Context, in *updateUserInput) (*getUserOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("updateUser"))

	api.Delete("/users/{id}", func(ctx context.Context, in *getUserInput) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("deleteUser"))

	api.Get("/categories/tree", func(ctx context.Context, _ *httpx.Empty) (*categoryTreeOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("getCategoryTree"))

	api.Get("/files/{filepath...}", func(ctx context.Context, in *downloadAssetInput) (*downloadAssetOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("downloadFile"))

	api.Patch("/settings", func(ctx context.Context, in *updateSettingsInput) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("updateSettings"))

	return r
}

func TestGenerateProducesStrictValidTypeScript7AndClientCalls(t *testing.T) {
	t.Parallel()

	r := buildSampleRouter()
	dir := t.TempDir()
	genFile := filepath.Join(dir, "api.gen.ts")

	if err := tsgen.WriteFile(genFile, r); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	raw, err := os.ReadFile(genFile)
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	code := string(raw)

	expectedSnippets := []string{
		`export type UserRole = "admin" | "member" | "viewer";`,
		`export interface PageUserDTO {`,
		`export interface CategoryNode {`,
		`children: CategoryNode[];`,
		`bio?: string | null;`,
		`async listUsers(params?: ListUsersParams, init?: RequestInit): Promise<PageUserDTO>`,
		`async getUser(params: GetUserParams, init?: RequestInit): Promise<UserDTO>`,
		`async createUser(params: CreateUserParams, body: CreateUserRequest, init?: RequestInit): Promise<UserDTO>`,
		`async updateUser(params: UpdateUserParams, body?: UpdateUserRequest | null, init?: RequestInit): Promise<UserDTO>`,
		`async deleteUser(params: DeleteUserParams, init?: RequestInit): Promise<void>`,
		`async downloadFile(params: DownloadFileParams, init?: RequestInit): Promise<ArrayBuffer>`,
	}
	for _, snippet := range expectedSnippets {
		if !strings.Contains(code, snippet) {
			t.Fatalf("generated TypeScript missing expected snippet %q\n--- FULL OUTPUT ---\n%s", snippet, code)
		}
	}

	// Verify secret `json:"-"` field was never emitted
	if strings.Contains(code, "Secret") || strings.Contains(code, "secret") {
		t.Fatalf("json:\"-\" field leaked into generated TypeScript:\n%s", code)
	}

	// Compile both api.gen.ts AND a strict consumer file using TypeScript 7 (tsgo / tsc)
	// if available in docs/node_modules/.bin/tsc!
	tscBin, err := filepath.Abs("../docs/node_modules/.bin/tsc")
	if err == nil {
		if _, statErr := os.Stat(tscBin); statErr == nil {
			consumer := `import { createApiClient, ApiError, type UserDTO, type UserRole } from "./api.gen.ts";

async function verifyClientUsage(customFetch: typeof fetch) {
	const api = createApiClient({ fetch: customFetch, baseUrl: "https://example.com" });

	const health: string = await api.checkHealth();
	const page1 = await api.listUsers();
	const page2 = await api.listUsers({ page: 2, role: "admin", tag: ["go", "svelte"] });
	const firstUser: UserDTO | undefined = page1.items[0];
	const user: UserDTO = await api.getUser({ id: 42 });
	const created: UserDTO = await api.createUser({ "X-Invite-Token": "inv_1" }, { email: "a@b.com", role: "member" });
	const updated: UserDTO = await api.updateUser({ id: 42 }, { bio: null });
	const patchedEmpty: UserDTO = await api.updateUser({ id: 42 });
	await api.deleteUser({ id: 42 });
	await api.updateSettings();
	await api.updateSettings({ dry_run: true }, { theme: "dark" });
	const tree = await api.getCategoryTree();
	const bytes: ArrayBuffer = await api.downloadFile({ filepath: "reports/2027/q1.pdf" });

	const role: UserRole = created.role;
	return { health, page2, firstUser, user, updated, patchedEmpty, tree, bytes, role, ApiError };
}
void verifyClientUsage;
`
			consumerFile := filepath.Join(dir, "consumer.ts")
			if err := os.WriteFile(consumerFile, []byte(consumer), 0o600); err != nil {
				t.Fatal(err)
			}
			tsconfig := `{
  "compilerOptions": {
    "strict": true,
    "noEmit": true,
    "target": "ES2023",
    "module": "ESNext",
    "moduleResolution": "bundler",
    "allowImportingTsExtensions": true,
    "noUnusedLocals": true,
    "noUnusedParameters": true
  },
  "include": ["api.gen.ts", "consumer.ts"]
}`
			tsconfigFile := filepath.Join(dir, "tsconfig.json")
			if err := os.WriteFile(tsconfigFile, []byte(tsconfig), 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(tscBin, "--project", tsconfigFile)
			out, runErr := cmd.CombinedOutput()
			if runErr != nil {
				t.Fatalf("TypeScript strict compiler rejected generated code: %v\n%s\n--- api.gen.ts ---\n%s", runErr, string(out), code)
			}
		}
	}
}

func TestGenerateRejectsDuplicateOperationIDs(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Get("/v1/ping", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("ping"))
	r.Get("/v2/ping", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("ping"))

	if _, err := tsgen.Generate(r); err == nil || !strings.Contains(err.Error(), "duplicate OperationID") {
		t.Fatalf("expected duplicate OperationID error, got %v", err)
	}
}

type customUUID [16]byte

type webhookInput struct {
	Signature string `header:"X-Signature" required:"true"`
	RawBody   []byte
}

type analyticsSummary struct {
	RequestID   customUUID       `json:"request_id"`
	CursorID    int64            `json:"cursor_id,string"`
	CountsByRole map[UserRole]int `json:"counts_by_role"`
	NullableTags []*string       `json:"nullable_tags"`
	EmptyMeta    struct{}        `json:"empty_meta"`
}

func TestGeneratedClientRuntimeExecutionAndCustomConfig(t *testing.T) {
	t.Parallel()

	r := buildSampleRouter()
	r.Post("/webhooks/stripe", func(ctx context.Context, in *webhookInput) (*struct{ Body analyticsSummary }, error) {
		return nil, nil
	}, httpx.WithOperationID("receiveWebhook"))

	var buf bytes.Buffer
	err := tsgen.Write(&buf, r, tsgen.Config{
		ClientName: "createBridgeClient",
		TypeMappings: map[reflect.Type]string{
			reflect.TypeFor[customUUID](): "string",
		},
	})
	if err != nil {
		t.Fatalf("tsgen.Write failed: %v", err)
	}

	code := buf.String()
	for _, want := range []string{
		`export function createBridgeClient(`,
		`request_id: string;`,
		`cursor_id: string;`,
		`counts_by_role: Partial<Record<UserRole, number>>;`,
		`nullable_tags: (string | null)[];`,
		`empty_meta: Record<string, never>;`,
		`async receiveWebhook(params: ReceiveWebhookParams, body: BodyInit, init?: RequestInit): Promise<AnalyticsSummary>`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("expected generated code to contain %q\n--- CODE ---\n%s", want, code)
		}
	}

	nodeBin, lookErr := exec.LookPath("node")
	if lookErr != nil {
		return
	}

	dir := t.TempDir()
	apiPath := filepath.Join(dir, "api.gen.ts")
	if err := os.WriteFile(apiPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	runtimeScript := `import assert from "node:assert/strict";
import { createBridgeClient, ApiError } from "./api.gen.ts";

const calls: Array<{ url: string; method?: string; headers: Record<string, string>; body?: unknown }> = [];

const client = createBridgeClient({
	baseUrl: "https://api.bridge.test/",
	headers: { "X-App": "bridge-docs" },
	fetch: async (input, init) => {
		const url = String(input);
		const headersObj: Record<string, string> = {};
		new Headers(init?.headers).forEach((v, k) => {
			headersObj[k] = v;
		});
		calls.push({ url, method: init?.method, headers: headersObj, body: init?.body });

		if (url.endsWith("/api/v1/users/404")) {
			return new Response(
				JSON.stringify({
					title: "Unprocessable Entity",
					status: 422,
					detail: "Request validation failed",
					errors: [{ location: "body.email", message: "must be valid" }],
				}),
				{ status: 422, headers: { "Content-Type": "application/problem+json" } },
			);
		}
		if (url.includes("/api/v1/files/")) {
			return new Response(new Uint8Array([1, 2, 3, 4]));
		}
		if (init?.method === "DELETE") {
			return new Response(null, { status: 204 });
		}
		return new Response(
			JSON.stringify({ items: [], total_count: 0 }),
			{ status: 200, headers: { "Content-Type": "application/json" } },
		);
	},
});

const page = await client.listUsers({ page: 2, tag: ["a", "b"] });
assert.equal(page.total_count, 0);
assert.equal(calls[0].url, "https://api.bridge.test/api/v1/users?page=2&tag=a&tag=b");
assert.equal(calls[0].headers["x-app"], "bridge-docs");

const buf = await client.downloadFile({ filepath: "docs/q1 report/summary.pdf" });
assert.equal(buf.byteLength, 4);
assert.equal(calls[1].url, "https://api.bridge.test/api/v1/files/docs/q1%20report/summary.pdf");

await client.deleteUser({ id: 9 });
assert.equal(calls[2].method, "DELETE");

let caught: unknown;
try {
	await client.getUser({ id: 404 });
} catch (err) {
	caught = err;
}
assert.ok(caught instanceof ApiError);
assert.equal(caught.status, 422);
assert.equal(caught.errors.length, 1);
assert.equal(caught.errors[0].location, "body.email");
`
	scriptPath := filepath.Join(dir, "run.ts")
	if err := os.WriteFile(scriptPath, []byte(runtimeScript), 0o600); err != nil {
		t.Fatal(err)
	}

	out, runErr := exec.Command(nodeBin, scriptPath).CombinedOutput()
	if runErr != nil {
		t.Fatalf("Node runtime verification failed: %v\n%s", runErr, string(out))
	}
}

type TicketPriority string

func (*TicketPriority) TSType() string {
	return `"urgent" | "high" | "normal" | "low"`
}

func TestPointerToTSTypeValueAndPointerReceiversDoNotPanic(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Patch("/tickets/{id}", func(ctx context.Context, in *patchTicketInput) (*struct{ Body patchTicketPayload }, error) {
		return nil, nil
	}, httpx.WithOperationID("patchTicket"))

	raw, err := tsgen.Generate(r)
	if err != nil {
		t.Fatalf("tsgen.Generate failed: %v", err)
	}
	code := string(raw)

	for _, want := range []string{
		`export type UserRole = "admin" | "member" | "viewer";`,
		`export type TicketPriority = "urgent" | "high" | "normal" | "low";`,
		`priority?: TicketPriority;`,
		`role?: UserRole | null;`,
		`priority?: TicketPriority | null;`,
		`fallback_roles: (UserRole | null)[];`,
		`role_priorities: Record<string, UserRole | null>;`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("expected generated code to contain %q\n--- CODE ---\n%s", want, code)
		}
	}
}

type patchTicketPayload struct {
	Role           *UserRole            `json:"role,omitzero"`
	Priority       *TicketPriority      `json:"priority,omitzero"`
	FallbackRoles  []*UserRole          `json:"fallback_roles"`
	RolePriorities map[string]*UserRole `json:"role_priorities"`
}

type patchTicketInput struct {
	ID       int64           `path:"id"`
	Priority *TicketPriority `query:"priority"`
	Body     patchTicketPayload
}

type patchFlagLeaseBody struct {
	ExpiresAt httpx.Patch[string]         `json:"expires_at,omitzero"`
	Priority  httpx.Patch[TicketPriority] `json:"priority"`
	Quota     httpx.Patch[int64]          `json:"quota,string,omitzero"`
}

type patchFlagLeaseInput struct {
	ID   int64 `path:"id"`
	Body patchFlagLeaseBody
}

func TestHttpxPatchSchemaAndDynamicHeadersCSRFCookieRuntime(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Get("/flags", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("listFlags"))
	r.Patch("/flags/{id}", func(ctx context.Context, in *patchFlagLeaseInput) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithOperationID("updateFlag"))

	raw, err := tsgen.Generate(r)
	if err != nil {
		t.Fatalf("tsgen.Generate failed: %v", err)
	}
	code := string(raw)

	for _, want := range []string{
		`headers?: HeadersInit | (() => HeadersInit | undefined);`,
		`csrfCookie?: string;`,
		`csrfHeader?: string;`,
		`expires_at?: string | null;`,
		`priority?: TicketPriority | null;`,
		`quota?: string | null;`,
	} {
		if !strings.Contains(code, want) {
			t.Fatalf("expected generated code to contain %q\n--- CODE ---\n%s", want, code)
		}
	}
	if strings.Contains(code, "Set:") || strings.Contains(code, "Value:") || strings.Contains(code, "interface PatchString") {
		t.Fatalf("expected httpx.Patch[T] not to emit wrapper interface:\n%s", code)
	}

	nodeBin, lookErr := exec.LookPath("node")
	if lookErr != nil {
		return
	}

	dir := t.TempDir()
	apiPath := filepath.Join(dir, "api.gen.ts")
	if err := os.WriteFile(apiPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	runtimeScript := `import assert from "node:assert/strict";
import { createApiClient } from "./api.gen.ts";

(globalThis as unknown as { document: { cookie: string } }).document = {
	cookie: "theme=dark; csrf_token=tok_abc_123; other=1",
};

let seq = 0;
const calls: Array<{ method?: string; headers: Record<string, string>; body?: unknown }> = [];

const api = createApiClient({
	csrfCookie: "csrf_token",
	headers: () => ({ "X-Seq": String(++seq) }),
	fetch: async (_input, init) => {
		const h: Record<string, string> = {};
		new Headers(init?.headers).forEach((v, k) => {
			h[k] = v;
		});
		calls.push({ method: init?.method, headers: h, body: init?.body });
		return new Response(null, { status: 204 });
	},
});

// Safe GET evaluates dynamic headers() but does NOT attach X-CSRF-Token
await api.listFlags();
assert.equal(calls[0].headers["x-seq"], "1");
assert.equal(calls[0].headers["x-csrf-token"], undefined);

// Unsafe PATCH evaluates dynamic headers(), attaches X-CSRF-Token from cookie, and serializes null Patch field
await api.updateFlag({ id: 7 }, { expires_at: null, priority: "urgent" });
assert.equal(calls[1].headers["x-seq"], "2");
assert.equal(calls[1].headers["x-csrf-token"], "tok_abc_123");
assert.equal(calls[1].body, JSON.stringify({ expires_at: null, priority: "urgent" }));
`
	scriptPath := filepath.Join(dir, "run.ts")
	if err := os.WriteFile(scriptPath, []byte(runtimeScript), 0o600); err != nil {
		t.Fatal(err)
	}

	out, runErr := exec.Command(nodeBin, scriptPath).CombinedOutput()
	if runErr != nil {
		t.Fatalf("Node runtime verification failed: %v\n%s", runErr, string(out))
	}
}
