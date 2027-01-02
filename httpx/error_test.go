package httpx_test

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/codedbyshoe/bridge/httpx"
)

func TestErrorConstructorsAndUnwrap(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		err    *httpx.Error
		status int
		title  string
	}{
		{"BadRequest", httpx.BadRequest("bad input"), http.StatusBadRequest, "Bad Request"},
		{"Unauthorized", httpx.Unauthorized("missing token"), http.StatusUnauthorized, "Unauthorized"},
		{"Forbidden", httpx.Forbidden("no access"), http.StatusForbidden, "Forbidden"},
		{"NotFound", httpx.NotFound("missing user"), http.StatusNotFound, "Not Found"},
		{"MethodNotAllowed", httpx.MethodNotAllowed("not allowed"), http.StatusMethodNotAllowed, "Method Not Allowed"},
		{"Conflict", httpx.Conflict("duplicate email"), http.StatusConflict, "Conflict"},
		{"ContentTooLarge", httpx.ContentTooLarge("too big"), http.StatusRequestEntityTooLarge, "Request Entity Too Large"},
		{"UnsupportedMediaType", httpx.UnsupportedMediaType("wrong media"), http.StatusUnsupportedMediaType, "Unsupported Media Type"},
		{"UnprocessableEntity", httpx.UnprocessableEntity("invalid", httpx.FieldError{Location: "body.name", Message: "required"}), http.StatusUnprocessableEntity, "Unprocessable Entity"},
		{"TooManyRequests", httpx.TooManyRequests("slow down"), http.StatusTooManyRequests, "Too Many Requests"},
		{"OutOfRangeLow", httpx.NewError(200, "not an error code"), http.StatusInternalServerError, "Internal Server Error"},
		{"OutOfRangeHigh", httpx.NewError(700, "unknown"), http.StatusInternalServerError, "Internal Server Error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.err.Status != tc.status {
				t.Fatalf("got status %d, want %d", tc.err.Status, tc.status)
			}
			if tc.err.Title != tc.title {
				t.Fatalf("got title %q, want %q", tc.err.Title, tc.title)
			}
		})
	}
}

func TestErrorInternalCauseNeverLeaksToJSON(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("pq: password authentication failed for user postgres")
	httpErr := httpx.InternalError(dbErr)

	if !errors.Is(httpErr, dbErr) {
		t.Fatalf("expected errors.Is(httpErr, dbErr) to be true")
	}
	if !strings.Contains(httpErr.Error(), dbErr.Error()) {
		t.Fatalf("expected server diagnostic Error() to include cause, got %q", httpErr.Error())
	}

	raw, err := json.Marshal(httpErr)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	payload := string(raw)
	if strings.Contains(payload, "postgres") || strings.Contains(payload, "password") {
		t.Fatalf("internal error leaked into JSON: %s", payload)
	}
}

func TestErrorImmutableBuildersAreConcurrencySafe(t *testing.T) {
	t.Parallel()

	sentinel := httpx.NotFound("resource not found")
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			cause := errors.New("underlying miss")
			derived := sentinel.
				WithCause(cause).
				WithType("https://example.com/errors/not-found").
				WithInstance("/users/42").
				WithErrors(httpx.FieldError{Location: "path.id", Message: "unknown id"})

			if !errors.Is(derived, cause) {
				t.Errorf("expected derived error to wrap cause")
			}
			if derived.Type == "" || derived.Instance == "" || len(derived.Errors) != 1 {
				t.Errorf("unexpected derived fields: %+v", derived)
			}
		})
	}
	wg.Wait()

	if sentinel.Cause != nil || sentinel.Type != "" || sentinel.Instance != "" || len(sentinel.Errors) != 0 {
		t.Fatalf("sentinel error was mutated: %+v", sentinel)
	}
}

func TestWriteErrorRendersStructuredAndUntypedErrorsSafely(t *testing.T) {
	t.Parallel()

	rec401 := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	httpx.WriteError(rec401, req, httpx.Unauthorized("expired session"))
	if rec401.Code != http.StatusUnauthorized || rec401.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("got status=%d ct=%q, want 401 %s", rec401.Code, rec401.Header().Get("Content-Type"), httpx.ErrorMediaType)
	}

	rec500 := httptest.NewRecorder()
	httpx.WriteError(rec500, req, errors.New("internal driver secret"))
	if rec500.Code != http.StatusInternalServerError || strings.Contains(rec500.Body.String(), "secret") {
		t.Fatalf("expected safe 500 response, got code=%d body=%s", rec500.Code, rec500.Body.String())
	}

	recHead := httptest.NewRecorder()
	httpx.WriteError(recHead, httptest.NewRequest(http.MethodHead, "/api/me", nil), httpx.NotFound("missing"))
	if recHead.Code != http.StatusNotFound || recHead.Body.Len() != 0 {
		t.Fatalf("expected HEAD WriteError to omit body, got code=%d len=%d", recHead.Code, recHead.Body.Len())
	}
}
