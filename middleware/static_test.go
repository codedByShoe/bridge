package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/middleware"
)

func TestStaticHandlerWithRouterFallbackAndSvelteKitSPA(t *testing.T) {
	t.Parallel()

	mockFS := fstest.MapFS{
		"build/index.html":                      {Data: []byte("<html>home</html>")},
		"build/200.html":                        {Data: []byte("<html>spa-shell</html>")},
		"build/pricing.html":                    {Data: []byte("<html>prerendered-pricing</html>")},
		"build/docs/index.html":                 {Data: []byte("<html>docs-index</html>")},
		"build/secret-dir/internal.txt":         {Data: []byte("hidden")},
		"build/_app/immutable/entry.abc123.js":  {Data: []byte("export const boot = 1;")},
		"build/favicon.svg":                     {Data: []byte("<svg></svg>")},
	}

	r := httpx.New()
	api := r.Group("/api/v1")
	api.Get("/health", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})

	r.Fallback(middleware.StaticHandler(middleware.StaticConfig{
		FS:     mockFS,
		Root:   "build",
		SPA:    true,
		MaxAge: 10 * time.Minute,
	}))

	// 1. Root "/" serves build/index.html with Cache-Control: no-cache
	recRoot := httptest.NewRecorder()
	r.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK || recRoot.Body.String() != "<html>home</html>" {
		t.Fatalf("root got status=%d body=%q", recRoot.Code, recRoot.Body.String())
	}
	if recRoot.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("HTML Cache-Control = %q, want no-cache", recRoot.Header().Get("Cache-Control"))
	}

	// 2. Hashed asset under /_app/immutable/ receives 1-year immutable Cache-Control
	recAsset := httptest.NewRecorder()
	r.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/_app/immutable/entry.abc123.js", nil))
	if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Body.String(), "boot = 1") {
		t.Fatalf("immutable asset failed: status=%d body=%q", recAsset.Code, recAsset.Body.String())
	}
	if recAsset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected immutable Cache-Control: %q", recAsset.Header().Get("Cache-Control"))
	}

	// 3. Regular static file receives configured MaxAge
	recFav := httptest.NewRecorder()
	r.ServeHTTP(recFav, httptest.NewRequest(http.MethodGet, "/favicon.svg", nil))
	if recFav.Header().Get("Cache-Control") != "public, max-age=600" {
		t.Fatalf("favicon Cache-Control = %q, want public, max-age=600", recFav.Header().Get("Cache-Control"))
	}

	// 4. Clean URL "/pricing" resolves prerendered "pricing.html"
	recPricing := httptest.NewRecorder()
	r.ServeHTTP(recPricing, httptest.NewRequest(http.MethodGet, "/pricing", nil))
	if recPricing.Code != http.StatusOK || recPricing.Body.String() != "<html>prerendered-pricing</html>" {
		t.Fatalf("clean URL /pricing got status=%d body=%q", recPricing.Code, recPricing.Body.String())
	}

	// 5. Directory with index.html ("/docs") resolves "docs/index.html"
	recDocs := httptest.NewRecorder()
	r.ServeHTTP(recDocs, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if recDocs.Code != http.StatusOK || recDocs.Body.String() != "<html>docs-index</html>" {
		t.Fatalf("directory index /docs got status=%d body=%q", recDocs.Code, recDocs.Body.String())
	}

	// 6. Client SPA route "/dashboard/settings" falls back to auto-detected "200.html"
	recSPA := httptest.NewRecorder()
	r.ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/dashboard/settings", nil))
	if recSPA.Code != http.StatusOK || recSPA.Body.String() != "<html>spa-shell</html>" {
		t.Fatalf("SPA route got status=%d body=%q", recSPA.Code, recSPA.Body.String())
	}

	// 7. Boundary-safe "/api-keys" UI route is NOT blocked by "/api" exclusion
	recAPIKeysPage := httptest.NewRecorder()
	r.ServeHTTP(recAPIKeysPage, httptest.NewRequest(http.MethodGet, "/api-keys", nil))
	if recAPIKeysPage.Code != http.StatusOK || recAPIKeysPage.Body.String() != "<html>spa-shell</html>" {
		t.Fatalf("/api-keys UI route should render SPA shell, got status=%d body=%q", recAPIKeysPage.Code, recAPIKeysPage.Body.String())
	}

	// 8. Missing .js asset must return 404 JSON Error, NEVER HTML disguised as JavaScript
	recMissingJS := httptest.NewRecorder()
	r.ServeHTTP(recMissingJS, httptest.NewRequest(http.MethodGet, "/_app/immutable/missing.js", nil))
	if recMissingJS.Code != http.StatusNotFound || recMissingJS.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("missing .js should 404 JSON, got status=%d ct=%q", recMissingJS.Code, recMissingJS.Header().Get("Content-Type"))
	}

	// 9. Unknown "/api/v1/missing" returns 404 JSON Error (excluded from SPA fallback)
	recAPIMiss := httptest.NewRecorder()
	r.ServeHTTP(recAPIMiss, httptest.NewRequest(http.MethodGet, "/api/v1/missing", nil))
	if recAPIMiss.Code != http.StatusNotFound || recAPIMiss.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("unknown /api route should 404 JSON, got status=%d ct=%q", recAPIMiss.Code, recAPIMiss.Header().Get("Content-Type"))
	}

	// 10. Matched API route and wrong-method 405 on API route still work
	recAPI := httptest.NewRecorder()
	r.ServeHTTP(recAPI, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if recAPI.Code != http.StatusNoContent {
		t.Fatalf("GET /api/v1/health got %d, want 204", recAPI.Code)
	}

	recAPI405 := httptest.NewRecorder()
	r.ServeHTTP(recAPI405, httptest.NewRequest(http.MethodPost, "/api/v1/health", nil))
	if recAPI405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v1/health got %d, want 405", recAPI405.Code)
	}
}

func TestStaticMiddlewareWithPrefixDelegatesUnmatched(t *testing.T) {
	t.Parallel()

	fsys := fstest.MapFS{
		"logo.txt":      {Data: []byte("bridge-logo")},
		"dir/note.txt":  {Data: []byte("note")},
	}

	h := middleware.Static(middleware.StaticConfig{
		FS:     fsys,
		Prefix: "/public",
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("downstream"))
	}))

	// Prefix hit serves static file
	recHit := httptest.NewRecorder()
	h.ServeHTTP(recHit, httptest.NewRequest(http.MethodGet, "/public/logo.txt", nil))
	if recHit.Code != http.StatusOK || recHit.Body.String() != "bridge-logo" {
		t.Fatalf("got status=%d body=%q", recHit.Code, recHit.Body.String())
	}

	// Directory without index.html does not expose directory listing and delegates downstream
	recDir := httptest.NewRecorder()
	h.ServeHTTP(recDir, httptest.NewRequest(http.MethodGet, "/public/dir", nil))
	if recDir.Code != http.StatusAccepted {
		t.Fatalf("directory without index should fall through, got %d", recDir.Code)
	}

	// Non-matching prefix delegates downstream
	recMiss := httptest.NewRecorder()
	h.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/other", nil))
	if recMiss.Code != http.StatusAccepted || recMiss.Body.String() != "downstream" {
		t.Fatalf("got status=%d body=%q", recMiss.Code, recMiss.Body.String())
	}
}
