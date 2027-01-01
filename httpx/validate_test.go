package httpx_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codedbyshoe/bridge/httpx"
)

type registerAccountBody struct {
	Email string `json:"email"`
	Age   int    `json:"age"`
}

func (b *registerAccountBody) Validate(v *httpx.Validator) {
	v.Check(strings.Contains(b.Email, "@"), "body.email", "must contain @")
	v.Checkf(b.Age >= 18, "body.age", "must be at least %d", 18)
}

type registerAccountInput struct {
	InviteCode string `header:"X-Invite-Code"`
	Body       registerAccountBody
}

func (in *registerAccountInput) Validate(v *httpx.Validator) {
	v.Check(len(in.InviteCode) == 6, "header.X-Invite-Code", "must be 6 characters")
}

func TestValidationAggregatesInputAndBodyErrors(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	called := false
	r.Post("/accounts", func(ctx context.Context, in *registerAccountInput) (*httpx.Empty, error) {
		called = true
		return &httpx.Empty{}, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/accounts", strings.NewReader(`{"email":"invalid","age":15}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Invite-Code", "abc")
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if called {
		t.Fatalf("handler should not execute when validation fails")
	}
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got status %d, want 422; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != httpx.ErrorMediaType {
		t.Fatalf("got Content-Type %q, want %q", ct, httpx.ErrorMediaType)
	}

	var httpErr httpx.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &httpErr); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if len(httpErr.Errors) != 3 {
		t.Fatalf("got %d field errors (%+v), want 3", len(httpErr.Errors), httpErr.Errors)
	}
}

type optionalBodyPatchInput struct {
	Body *registerAccountBody
}

func TestValidationSkipsNilOptionalBody(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Patch("/accounts", func(ctx context.Context, in *optionalBodyPatchInput) (*httpx.Empty, error) {
		if in.Body != nil {
			t.Errorf("expected nil Body when omitted")
		}
		return nil, nil
	})

	// Empty body: nil *Body should not trigger Body.Validate
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/accounts", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got status %d, want 204; body=%s", rec.Code, rec.Body.String())
	}

	// Non-empty invalid body: *Body should trigger Body.Validate
	req := httptest.NewRequest(http.MethodPatch, "/accounts", strings.NewReader(`{"email":"bad","age":10}`))
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got status %d, want 422", rec2.Code)
	}
}

type listItemsInput struct {
	httpx.Pagination
	Category string `query:"category" default:"all"`
}

type pageResult struct {
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
	Category string `json:"category"`
}

type listItemsOutput struct {
	Body pageResult
}

func TestPaginationAndGo127PromotedStructLiterals(t *testing.T) {
	t.Parallel()

	// Verify Go 1.27 promoted field keys in composite literals work directly with embedded Pagination.
	direct := listItemsInput{
		Page:     3,
		PerPage:  15,
		Category: "books",
	}
	if direct.Limit() != 15 || direct.Offset() != 30 {
		t.Fatalf("unexpected limit/offset: limit=%d offset=%d", direct.Limit(), direct.Offset())
	}

	r := httpx.New()
	r.Get("/items", func(ctx context.Context, in *listItemsInput) (*listItemsOutput, error) {
		return &listItemsOutput{
			Body: pageResult{
				Limit:    in.Limit(),
				Offset:   in.Offset(),
				Category: in.Category,
			},
		}, nil
	})

	// Defaults applied
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var res pageResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.Limit != 20 || res.Offset != 0 || res.Category != "all" {
		t.Fatalf("unexpected default pagination result: %+v", res)
	}

	// Out-of-bounds per_page rejected by promoted Pagination.Validate
	recInvalid := httptest.NewRecorder()
	r.ServeHTTP(recInvalid, httptest.NewRequest(http.MethodGet, "/items?page=0&per_page=500", nil))
	if recInvalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", recInvalid.Code)
	}
}
