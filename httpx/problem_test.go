package httpx_test

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/codedbyshoe/bridge/httpx"
)

func TestProblemConstructorsAndUnwrap(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		prob   *httpx.Problem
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
		{"OutOfRangeLow", httpx.NewProblem(200, "not an error code"), http.StatusInternalServerError, "Internal Server Error"},
		{"OutOfRangeHigh", httpx.NewProblem(700, "unknown"), http.StatusInternalServerError, "Internal Server Error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.prob.Status != tc.status {
				t.Fatalf("got status %d, want %d", tc.prob.Status, tc.status)
			}
			if tc.prob.Title != tc.title {
				t.Fatalf("got title %q, want %q", tc.prob.Title, tc.title)
			}
		})
	}
}

func TestProblemInternalCauseNeverLeaksToJSON(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("pq: password authentication failed for user postgres")
	prob := httpx.InternalError(dbErr)

	if !errors.Is(prob, dbErr) {
		t.Fatalf("expected errors.Is(prob, dbErr) to be true")
	}
	if !strings.Contains(prob.Error(), dbErr.Error()) {
		t.Fatalf("expected server diagnostic Error() to include cause, got %q", prob.Error())
	}

	raw, err := json.Marshal(prob)
	if err != nil {
		t.Fatalf("marshal problem: %v", err)
	}
	payload := string(raw)
	if strings.Contains(payload, "postgres") || strings.Contains(payload, "password") {
		t.Fatalf("internal error leaked into JSON: %s", payload)
	}
}

func TestProblemImmutableBuildersAreConcurrencySafe(t *testing.T) {
	t.Parallel()

	sentinel := httpx.NotFound("resource not found")
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			cause := errors.New("underlying miss")
			derived := sentinel.
				WithCause(cause).
				WithType("https://example.com/problems/not-found").
				WithInstance("/users/42").
				WithErrors(httpx.FieldError{Location: "path.id", Message: "unknown id"})

			if !errors.Is(derived, cause) {
				t.Errorf("expected derived problem to wrap cause")
			}
			if derived.Type == "" || derived.Instance == "" || len(derived.Errors) != 1 {
				t.Errorf("unexpected derived fields: %+v", derived)
			}
		})
	}
	wg.Wait()

	if sentinel.Cause != nil || sentinel.Type != "" || sentinel.Instance != "" || len(sentinel.Errors) != 0 {
		t.Fatalf("sentinel problem was mutated: %+v", sentinel)
	}
}
