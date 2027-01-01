package httpx_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/httpx"
)

var errDomainNotFound = errors.New("record not found in repository")

type echoIDInput struct {
	ID int64 `path:"id"`
}

type echoIDOutput struct {
	Status int
	Body   map[string]any
}

type userController struct{}

func (userController) GetByID(ctx context.Context, in *echoIDInput) (*echoIDOutput, error) {
	req := httpx.RequestFromContext(ctx)
	var reqPath string
	if req != nil {
		reqPath = req.URL.Path
	}
	return &echoIDOutput{
		Body: map[string]any{
			"id":   in.ID,
			"path": reqPath,
		},
	}, nil
}

func deleteUserHandler(ctx context.Context, in *echoIDInput) (*httpx.Empty, error) {
	return nil, nil
}

func TestRouterGroupsMiddlewareExactRootAndJSON404And405(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	var order []string
	recordMW := func(name string) httpx.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				order = append(order, name)
				w.Header().Add("X-MW", name)
				next.ServeHTTP(w, req)
			})
		}
	}

	r := httpx.New(
		httpx.WithLogger(logger),
		httpx.WithErrorMapper(func(ctx context.Context, err error) *httpx.Error {
			if errors.Is(err, errDomainNotFound) {
				return httpx.NotFound("mapped domain entity not found")
			}
			return nil
		}),
	)
	r.Use(recordMW("router"))

	// Root "/" must match ONLY "/" and not become a catch-all
	r.Get("/", func(ctx context.Context, _ *httpx.Empty) (*echoIDOutput, error) {
		return &echoIDOutput{Body: map[string]any{"root": true}}, nil
	}, httpx.WithOperationID("getHome"))

	api := r.Group("/api/v1", recordMW("api"))
	users := api.Group("users/", recordMW("users"))

	// Group "/" must match "/api/v1/users" cleanly
	users.Get("/", func(ctx context.Context, _ *httpx.Empty) (*echoIDOutput, error) {
		return &echoIDOutput{Body: map[string]any{"list": true}}, nil
	})

	ctrl := userController{}
	users.Get("/{id}", ctrl.GetByID, httpx.WithMiddleware(recordMW("route")))
	users.Delete("/{id}", deleteUserHandler)

	users.Post("/boom", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, errors.New("secret sql connection string leaked")
	})

	users.Get("/missing-entity", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, errDomainNotFound
	})

	// Escape hatch raw net/http handler on group
	api.HandleFunc("GET /raw", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("raw-ok"))
	})

	// 1. Exact root "/" works
	recRoot := httptest.NewRecorder()
	r.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK {
		t.Fatalf("root got %d, want 200", recRoot.Code)
	}

	// 2. Unknown path returns 404 Error JSON (NOT matched by "/") and runs router middleware
	order = nil
	rec404 := httptest.NewRecorder()
	r.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
	if rec404.Code != http.StatusNotFound || rec404.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("expected 404 Error JSON, got status=%d ct=%q body=%s", rec404.Code, rec404.Header().Get("Content-Type"), rec404.Body.String())
	}
	if !slices.Equal(order, []string{"router"}) {
		t.Fatalf("expected router middleware on 404, got %v", order)
	}

	// 3. Method mismatch returns 405 Error JSON with Allow header
	rec405 := httptest.NewRecorder()
	r.ServeHTTP(rec405, httptest.NewRequest(http.MethodPut, "/api/v1/users/123", nil))
	if rec405.Code != http.StatusMethodNotAllowed || rec405.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("expected 405 Error JSON, got status=%d ct=%q", rec405.Code, rec405.Header().Get("Content-Type"))
	}
	allow := rec405.Header().Get("Allow")
	if !strings.Contains(allow, "GET") || !strings.Contains(allow, "DELETE") {
		t.Fatalf("expected Allow header to list GET and DELETE, got %q", allow)
	}

	// 4. Nested group + route middleware order & RequestFromContext
	order = nil
	recUser := httptest.NewRecorder()
	r.ServeHTTP(recUser, httptest.NewRequest(http.MethodGet, "/api/v1/users/42", nil))
	if recUser.Code != http.StatusOK {
		t.Fatalf("get user got %d: %s", recUser.Code, recUser.Body.String())
	}
	wantOrder := []string{"router", "api", "users", "route"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("middleware order = %v, want %v", order, wantOrder)
	}

	// 5. Group "/" normalized to "/api/v1/users"
	recList := httptest.NewRecorder()
	r.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("group root got %d, want 200", recList.Code)
	}

	// 6. Custom ErrorMapper converts domain error to 404 without logging as 500
	logBuf.Reset()
	recMapped := httptest.NewRecorder()
	r.ServeHTTP(recMapped, httptest.NewRequest(http.MethodGet, "/api/v1/users/missing-entity", nil))
	if recMapped.Code != http.StatusNotFound {
		t.Fatalf("mapped error got %d, want 404", recMapped.Code)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("4xx mapped error should not log as server error, got %s", logBuf.String())
	}

	// 7. Unexpected 500 error logs via slog and masks secret error message in JSON response
	rec500 := httptest.NewRecorder()
	r.ServeHTTP(rec500, httptest.NewRequest(http.MethodPost, "/api/v1/users/boom", nil))
	if rec500.Code != http.StatusInternalServerError {
		t.Fatalf("500 route got %d", rec500.Code)
	}
	if strings.Contains(rec500.Body.String(), "secret sql") {
		t.Fatalf("500 response leaked internal error: %s", rec500.Body.String())
	}
	if !strings.Contains(logBuf.String(), "secret sql connection string leaked") {
		t.Fatalf("expected slog output to contain internal error cause, got %s", logBuf.String())
	}

	// 8. Escape hatch raw HandleFunc inherits group prefix and middleware
	recRaw := httptest.NewRecorder()
	r.ServeHTTP(recRaw, httptest.NewRequest(http.MethodGet, "/api/v1/raw", nil))
	if recRaw.Code != http.StatusAccepted || recRaw.Body.String() != "raw-ok" {
		t.Fatalf("raw route got status=%d body=%q", recRaw.Code, recRaw.Body.String())
	}
}

func TestRouteIntrospectionMetadataForTSGen(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	ctrl := userController{}

	r.Get("/", func(ctx context.Context, _ *httpx.Empty) (*echoIDOutput, error) {
		return nil, nil
	}, httpx.WithOperationID("home"))

	v1 := r.Group("/api/v1")
	v1.Get("/users/{id}", ctrl.GetByID)
	v1.Delete("/users/{id}", deleteUserHandler)
	v1.Put("/users/{id}", func(ctx context.Context, in *echoIDInput) (*echoIDOutput, error) {
		return nil, nil
	}, httpx.WithDefaultStatus(http.StatusAccepted))

	routes := r.Routes()
	if len(routes) != 4 {
		t.Fatalf("got %d routes, want 4", len(routes))
	}

	if routes[0].OperationID != "home" || routes[0].Pattern != "/" {
		t.Fatalf("unexpected route[0]: %+v", routes[0])
	}
	if routes[1].OperationID != "getByID" || routes[1].Pattern != "/api/v1/users/{id}" || len(routes[1].Params) != 1 {
		t.Fatalf("unexpected route[1]: %+v", routes[1])
	}
	if routes[2].OperationID != "deleteUserHandler" || routes[2].DefaultStatus != http.StatusNoContent || routes[2].ResponseBody != nil {
		t.Fatalf("unexpected route[2]: %+v", routes[2])
	}
	if routes[3].OperationID != "putApiV1UsersById" || routes[3].DefaultStatus != http.StatusAccepted {
		t.Fatalf("unexpected route[3]: %+v", routes[3])
	}
}

func TestOtherHTTPMethodsOnRouterAndGroup(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Put("/p", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	r.Patch("/pa", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	r.Delete("/d", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	r.Method("OPTIONS", "/opt", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })

	g := r.Group("/g")
	g.Use(func(next http.Handler) http.Handler { return next })
	g.Post("/po", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	g.Patch("/pa", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	g.Method("OPTIONS", "/opt", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	g.Handle("GET /h", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	r.Handle("GET /rh", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	checks := []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/p"},
		{http.MethodPatch, "/pa"},
		{http.MethodDelete, "/d"},
		{http.MethodOptions, "/opt"},
		{http.MethodPost, "/g/po"},
		{http.MethodPatch, "/g/pa"},
		{http.MethodOptions, "/g/opt"},
		{http.MethodGet, "/g/h"},
		{http.MethodGet, "/rh"},
	}

	for _, c := range checks {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusNoContent {
			var e httpx.Error
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
			t.Fatalf("%s %s got %d (%+v), want 204", c.method, c.path, rec.Code, e)
		}
	}
}

func TestRouterFallbackPreservesMatchedRoutesAnd405(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Post("/api/items", func(ctx context.Context, _ *httpx.Empty) (*httpx.Empty, error) {
		return nil, nil
	})
	r.Fallback(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>spa</html>"))
	}))

	// 1. Registered POST route matches directly
	recPost := httptest.NewRecorder()
	r.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/items", nil))
	if recPost.Code != http.StatusNoContent {
		t.Fatalf("POST /api/items got %d, want 204", recPost.Code)
	}

	// 2. Wrong method on registered route still returns 405 JSON Error (not swallowed by Fallback)
	rec405 := httptest.NewRecorder()
	r.ServeHTTP(rec405, httptest.NewRequest(http.MethodGet, "/api/items", nil))
	if rec405.Code != http.StatusMethodNotAllowed || rec405.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("GET /api/items got status=%d ct=%q, want 405 %s", rec405.Code, rec405.Header().Get("Content-Type"), httpx.ErrorMediaType)
	}

	// 3. Unmatched path delegates to Fallback handler
	recSPA := httptest.NewRecorder()
	r.ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/dashboard/settings", nil))
	if recSPA.Code != http.StatusOK || recSPA.Body.String() != "<html>spa</html>" {
		t.Fatalf("GET /dashboard/settings got status=%d body=%q", recSPA.Code, recSPA.Body.String())
	}
}
