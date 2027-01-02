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
	if direct.Limit() != 15 || direct.Offset() != 30 || direct.Limit64() != 15 || direct.Offset64() != 30 || direct.TotalPages(31) != 3 {
		t.Fatalf("unexpected pagination helpers: limit=%d offset=%d pages=%d", direct.Limit(), direct.Offset(), direct.TotalPages(31))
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

	// per_page=200 (common dropdown batch size) is accepted within DefaultMaxPerPage (500)
	rec200 := httptest.NewRecorder()
	r.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/items?page=1&per_page=200", nil))
	if rec200.Code != http.StatusOK {
		t.Fatalf("got %d for per_page=200, want 200", rec200.Code)
	}

	// Out-of-bounds per_page (> 500) rejected by promoted Pagination.Validate
	recInvalid := httptest.NewRecorder()
	r.ServeHTTP(recInvalid, httptest.NewRequest(http.MethodGet, "/items?page=0&per_page=501", nil))
	if recInvalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", recInvalid.Code)
	}
}

type delegatingBodyInput struct {
	Body registerAccountBody
}

func (in *delegatingBodyInput) Validate(v *httpx.Validator) {
	// Even if a caller manually delegates to in.Body.Validate(v), httpx
	// deduplicates identical (location, message) FieldErrors automatically.
	in.Body.Validate(v)
}

type FilterMixin struct {
	Status string `query:"status" default:"active"`
}

func (f *FilterMixin) Validate(v *httpx.Validator) {
	v.Check(f.Status == "active" || f.Status == "archived", "query.status", "must be active or archived")
}

type multiMixinListInput struct {
	httpx.Pagination
	FilterMixin
}

func TestValidatorDeduplicationAndMultipleEmbeddedMixins(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Post("/dedup", func(ctx context.Context, in *delegatingBodyInput) (*httpx.Empty, error) {
		return &httpx.Empty{}, nil
	})
	r.Get("/mixins", func(ctx context.Context, in *multiMixinListInput) (*httpx.Empty, error) {
		return &httpx.Empty{}, nil
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/dedup", strings.NewReader(`{"email":"bad","age":12}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", rec.Code)
	}
	var errResp httpx.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatal(err)
	}
	if len(errResp.Errors) != 2 {
		t.Fatalf("expected 2 deduplicated errors, got %d: %+v", len(errResp.Errors), errResp.Errors)
	}

	// Both Pagination.Validate and filterMixin.Validate run despite Go selector cancellation!
	recMix := httptest.NewRecorder()
	r.ServeHTTP(recMix, httptest.NewRequest(http.MethodGet, "/mixins?page=0&status=bogus", nil))
	if recMix.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", recMix.Code)
	}
	var mixErr httpx.Error
	if err := json.Unmarshal(recMix.Body.Bytes(), &mixErr); err != nil {
		t.Fatal(err)
	}
	if len(mixErr.Errors) != 2 {
		t.Fatalf("expected 2 errors from both embedded mixins, got %d: %+v", len(mixErr.Errors), mixErr.Errors)
	}
}

func TestEmbeddedPaginationRunsWithOuterValidateAndHonorsValidateMax(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Get("/omitted", func(ctx context.Context, in *omittedPaginationCallInput) (*httpx.Empty, error) {
		return &httpx.Empty{}, nil
	})
	r.Get("/strict", func(ctx context.Context, in *stricterMaxPaginationInput) (*httpx.Empty, error) {
		return &httpx.Empty{}, nil
	})
	r.Get("/higher", func(ctx context.Context, in *higherMaxPaginationInput) (*httpx.Empty, error) {
		return &httpx.Empty{}, nil
	})

	// 1. Outer Validate forgot in.Pagination.Validate(v): both status and pagination errors are caught.
	recOmitted := httptest.NewRecorder()
	r.ServeHTTP(recOmitted, httptest.NewRequest(http.MethodGet, "/omitted?page=0&per_page=999&status=bad", nil))
	if recOmitted.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", recOmitted.Code)
	}
	var omitErr httpx.Error
	if err := json.Unmarshal(recOmitted.Body.Bytes(), &omitErr); err != nil {
		t.Fatal(err)
	}
	if len(omitErr.Errors) != 3 {
		t.Fatalf("expected 3 errors (status + page + per_page), got %d: %+v", len(omitErr.Errors), omitErr.Errors)
	}

	// 2. Stricter ValidateMax(v, 100) with per_page=600 emits only 1 query.per_page error ("between 1 and 100").
	recStrict := httptest.NewRecorder()
	r.ServeHTTP(recStrict, httptest.NewRequest(http.MethodGet, "/strict?per_page=600", nil))
	if recStrict.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got %d, want 422", recStrict.Code)
	}
	var strictErr httpx.Error
	if err := json.Unmarshal(recStrict.Body.Bytes(), &strictErr); err != nil {
		t.Fatal(err)
	}
	if len(strictErr.Errors) != 1 || !strings.Contains(strictErr.Errors[0].Message, "100") {
		t.Fatalf("expected single max-100 error, got %+v", strictErr.Errors)
	}

	// 3. Higher ValidateMax(v, 1000) allows per_page=800 without default 500 fallback rejecting it.
	recHigher := httptest.NewRecorder()
	r.ServeHTTP(recHigher, httptest.NewRequest(http.MethodGet, "/higher?per_page=800", nil))
	if recHigher.Code != http.StatusNoContent {
		t.Fatalf("got %d for per_page=800 with max 1000, want 204: %s", recHigher.Code, recHigher.Body.String())
	}
}

type omittedPaginationCallInput struct {
	httpx.Pagination
	Status string `query:"status" default:"open"`
}

func (in *omittedPaginationCallInput) Validate(v *httpx.Validator) {
	// Intentionally omits in.Pagination.Validate(v); httpx must still enforce
	// embedded Pagination bounds automatically.
	v.Check(in.Status == "open" || in.Status == "closed", "query.status", "must be open or closed")
}

type stricterMaxPaginationInput struct {
	httpx.Pagination
}

func (in *stricterMaxPaginationInput) Validate(v *httpx.Validator) {
	in.Pagination.ValidateMax(v, 100)
}

type higherMaxPaginationInput struct {
	httpx.Pagination
}

func (in *higherMaxPaginationInput) Validate(v *httpx.Validator) {
	in.Pagination.ValidateMax(v, 1000)
}
