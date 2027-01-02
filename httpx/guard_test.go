package httpx_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/httpx"
)

type guardPrincipalKey struct{}

type guardedCreateInput struct {
	Body struct {
		Key string `json:"key"`
	}
}

func (in *guardedCreateInput) Validate(v *httpx.Validator) {
	v.Check(strings.TrimSpace(in.Body.Key) != "", "body.key", "is required")
}

type guardedCreateOutput struct {
	Body struct {
		Actor string `json:"actor"`
		Key   string `json:"key"`
	}
}

func TestGuardRunsBeforeBindAndValidateAndPreservesRequestFromContext(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	errSessionStoreDown := errors.New("sqlite busy opening sessions table")

	var routerMWSawRequest, groupMWSawRequest bool

	r := httpx.New(httpx.WithLogger(logger))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			routerMWSawRequest = httpx.RequestFromContext(req.Context()) == req
			next.ServeHTTP(w, req)
		})
	})

	requireAuth := httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
		groupMWSawRequest = httpx.RequestFromContext(ctx) == req
		switch req.Header.Get("X-Session") {
		case "":
			return nil, httpx.Unauthorized("sign in required")
		case "db-down":
			return nil, errSessionStoreDown
		case "viewer":
			return context.WithValue(ctx, guardPrincipalKey{}, "viewer"), nil
		case "operator":
			return context.WithValue(ctx, guardPrincipalKey{}, "operator"), nil
		default:
			return nil, httpx.Unauthorized("invalid session")
		}
	})

	requireOperator := httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
		role, _ := ctx.Value(guardPrincipalKey{}).(string)
		if role != "operator" {
			return nil, httpx.Forbidden("operator role required")
		}
		return ctx, nil
	})

	api := r.Group("/api/v1", requireAuth)
	api.Post("/flags", func(ctx context.Context, in *guardedCreateInput) (*guardedCreateOutput, error) {
		role, _ := ctx.Value(guardPrincipalKey{}).(string)
		out := &guardedCreateOutput{}
		out.Body.Actor = role
		out.Body.Key = in.Body.Key
		return out, nil
	}, httpx.WithMiddleware(requireOperator))

	// 1. Unauthenticated request with invalid empty JSON body MUST return 401 (NOT 400/422!)
	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/v1/flags", strings.NewReader(`{}`))
	reqUnauth.Header.Set("Content-Type", "application/json")
	recUnauth := httptest.NewRecorder()
	r.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before body validation, got %d: %s", recUnauth.Code, recUnauth.Body.String())
	}
	if !routerMWSawRequest || !groupMWSawRequest {
		t.Fatalf("expected RequestFromContext to be populated in router (%v) and group (%v) middlewares",
			routerMWSawRequest, groupMWSawRequest)
	}

	// 2. Viewer role with invalid empty JSON body MUST return 403 (NOT 422!)
	reqForbidden := httptest.NewRequest(http.MethodPost, "/api/v1/flags", strings.NewReader(`{}`))
	reqForbidden.Header.Set("Content-Type", "application/json")
	reqForbidden.Header.Set("X-Session", "viewer")
	recForbidden := httptest.NewRecorder()
	r.ServeHTTP(recForbidden, reqForbidden)
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before body validation, got %d: %s", recForbidden.Code, recForbidden.Body.String())
	}

	// 3. Operator role with invalid empty JSON body reaches validation and returns 422
	reqInvalid := httptest.NewRequest(http.MethodPost, "/api/v1/flags", strings.NewReader(`{}`))
	reqInvalid.Header.Set("Content-Type", "application/json")
	reqInvalid.Header.Set("X-Session", "operator")
	recInvalid := httptest.NewRecorder()
	r.ServeHTTP(recInvalid, reqInvalid)
	if recInvalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for authenticated operator with invalid body, got %d", recInvalid.Code)
	}

	// 4. Operator role with valid body succeeds and receives Guard-enriched context
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/flags", strings.NewReader(`{"key":"new_checkout"}`))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("X-Session", "operator")
	recOK := httptest.NewRecorder()
	r.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK || strings.TrimSpace(recOK.Body.String()) != `{"actor":"operator","key":"new_checkout"}` {
		t.Fatalf("unexpected 200 response: code=%d body=%s", recOK.Code, recOK.Body.String())
	}

	// 5. Internal error in Guard logs via Router logger without leaking cause to client
	req500 := httptest.NewRequest(http.MethodPost, "/api/v1/flags", strings.NewReader(`{"key":"x"}`))
	req500.Header.Set("Content-Type", "application/json")
	req500.Header.Set("X-Session", "db-down")
	rec500 := httptest.NewRecorder()
	r.ServeHTTP(rec500, req500)
	if rec500.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on unexpected Guard error, got %d", rec500.Code)
	}
	if strings.Contains(rec500.Body.String(), "sqlite") {
		t.Fatalf("internal Guard error leaked to response: %s", rec500.Body.String())
	}
	if !strings.Contains(logBuf.String(), "sqlite busy opening sessions table") {
		t.Fatalf("expected Guard 500 error to log via router logger, got %s", logBuf.String())
	}

	// 6. Standalone Guard (outside httpx.Router) falls back cleanly to httpx.WriteError
	standalone := httpx.Guard(func(ctx context.Context, req *http.Request) (context.Context, error) {
		return nil, httpx.Forbidden("standalone denied")
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	recStandalone := httptest.NewRecorder()
	standalone.ServeHTTP(recStandalone, httptest.NewRequest(http.MethodGet, "/standalone", nil))
	if recStandalone.Code != http.StatusForbidden || recStandalone.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("unexpected standalone Guard response: code=%d ct=%q", recStandalone.Code, recStandalone.Header().Get("Content-Type"))
	}
	var parsed httpx.Error
	if err := json.Unmarshal(recStandalone.Body.Bytes(), &parsed); err != nil || parsed.Detail != "standalone denied" {
		t.Fatalf("unexpected standalone Guard JSON: err=%v body=%s", err, recStandalone.Body.String())
	}
}
