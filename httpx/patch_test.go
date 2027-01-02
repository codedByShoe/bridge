package httpx_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
)

type patchFlagBody struct {
	Description *string             `json:"description,omitzero"`
	ExpiresAt   httpx.Patch[string] `json:"expires_at,omitzero"`
	Rollout     httpx.Patch[int]    `json:"rollout,omitzero"`
}

type patchFlagInput struct {
	Body patchFlagBody
}

func (b *patchFlagBody) Validate(v *httpx.Validator) {
	if b.ExpiresAt.HasValue() {
		_, err := time.Parse(time.RFC3339, b.ExpiresAt.Value)
		v.Check(err == nil, "body.expires_at", "must be a valid RFC3339 timestamp")
	}
	if b.Rollout.HasValue() {
		v.Check(b.Rollout.Value >= 0 && b.Rollout.Value <= 100, "body.rollout", "must be between 0 and 100")
	}
}

type patchFlagOutput struct {
	Body struct {
		ExpiresSet  bool    `json:"expires_set"`
		ExpiresNull bool    `json:"expires_null"`
		Merged      *string `json:"merged"`
	}
}

func TestPatchTriStateUnmarshalValidateMarshalAndApply(t *testing.T) {
	t.Parallel()

	existing := "2027-06-01T00:00:00Z"

	r := httpx.New()
	r.Patch("/flags", func(ctx context.Context, in *patchFlagInput) (*patchFlagOutput, error) {
		cur := existing
		out := &patchFlagOutput{}
		out.Body.ExpiresSet = in.Body.ExpiresAt.Set
		out.Body.ExpiresNull = in.Body.ExpiresAt.Null
		out.Body.Merged = in.Body.ExpiresAt.Apply(&cur)
		return out, nil
	})

	// 1. Omitted field keeps Set=false, Null=false, and Apply preserves existing pointer
	reqOmit := httptest.NewRequest(http.MethodPatch, "/flags", strings.NewReader(`{}`))
	reqOmit.Header.Set("Content-Type", "application/json")
	recOmit := httptest.NewRecorder()
	r.ServeHTTP(recOmit, reqOmit)
	if recOmit.Code != http.StatusOK {
		t.Fatalf("omitted PATCH got %d: %s", recOmit.Code, recOmit.Body.String())
	}
	if got := strings.TrimSpace(recOmit.Body.String()); got != `{"expires_set":false,"expires_null":false,"merged":"2027-06-01T00:00:00Z"}` {
		t.Fatalf("unexpected omitted response: %s", got)
	}

	// 2. Explicit JSON null sets Set=true, Null=true, and Apply clears to nil
	reqNull := httptest.NewRequest(http.MethodPatch, "/flags", strings.NewReader(`{"expires_at":null}`))
	reqNull.Header.Set("Content-Type", "application/json")
	recNull := httptest.NewRecorder()
	r.ServeHTTP(recNull, reqNull)
	if recNull.Code != http.StatusOK {
		t.Fatalf("null PATCH got %d: %s", recNull.Code, recNull.Body.String())
	}
	if got := strings.TrimSpace(recNull.Body.String()); got != `{"expires_set":true,"expires_null":true,"merged":null}` {
		t.Fatalf("unexpected null response: %s", got)
	}

	// 3. Concrete valid value sets Set=true, Null=false, and Apply updates value
	reqVal := httptest.NewRequest(http.MethodPatch, "/flags", strings.NewReader(`{"expires_at":"2027-12-31T23:59:59Z","rollout":50}`))
	reqVal.Header.Set("Content-Type", "application/json")
	recVal := httptest.NewRecorder()
	r.ServeHTTP(recVal, reqVal)
	if recVal.Code != http.StatusOK {
		t.Fatalf("value PATCH got %d: %s", recVal.Code, recVal.Body.String())
	}
	if got := strings.TrimSpace(recVal.Body.String()); got != `{"expires_set":true,"expires_null":false,"merged":"2027-12-31T23:59:59Z"}` {
		t.Fatalf("unexpected value response: %s", got)
	}

	// 4. Invalid domain value reaches Validate() and returns 422 at body.expires_at (NOT untargeted 400!)
	reqInvalid := httptest.NewRequest(http.MethodPatch, "/flags", strings.NewReader(`{"expires_at":"not-a-timestamp"}`))
	reqInvalid.Header.Set("Content-Type", "application/json")
	recInvalid := httptest.NewRecorder()
	r.ServeHTTP(recInvalid, reqInvalid)
	if recInvalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for malformed RFC3339 string, got %d: %s", recInvalid.Code, recInvalid.Body.String())
	}
	var err422 httpx.Error
	if err := json.Unmarshal(recInvalid.Body.Bytes(), &err422); err != nil {
		t.Fatalf("decode 422 error: %v", err)
	}
	if len(err422.Errors) != 1 || err422.Errors[0].Location != "body.expires_at" {
		t.Fatalf("expected 422 error at body.expires_at, got %+v", err422.Errors)
	}

	// 5. Wrong JSON token kind (e.g. number instead of string) preserves exact body.expires_at JSONPointer in 400
	reqWrongType := httptest.NewRequest(http.MethodPatch, "/flags", strings.NewReader(`{"expires_at":12345}`))
	reqWrongType.Header.Set("Content-Type", "application/json")
	recWrongType := httptest.NewRecorder()
	r.ServeHTTP(recWrongType, reqWrongType)
	if recWrongType.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong JSON type, got %d: %s", recWrongType.Code, recWrongType.Body.String())
	}
	var err400 httpx.Error
	if err := json.Unmarshal(recWrongType.Body.Bytes(), &err400); err != nil {
		t.Fatalf("decode 400 error: %v", err)
	}
	if len(err400.Errors) != 1 || err400.Errors[0].Location != "body.expires_at" {
		t.Fatalf("expected 400 location body.expires_at, got %+v", err400.Errors)
	}

	// 6. MarshalJSONTo + IsZero (`omitzero`) round-trip
	bOmit, err := json.Marshal(patchFlagBody{})
	if err != nil || string(bOmit) != `{}` {
		t.Fatalf("expected omitted Patch fields to omitzero as {}, got %s (err=%v)", bOmit, err)
	}
	bNull, err := json.Marshal(patchFlagBody{ExpiresAt: httpx.PatchNull[string]()})
	if err != nil || string(bNull) != `{"expires_at":null}` {
		t.Fatalf("expected PatchNull to marshal as null, got %s (err=%v)", bNull, err)
	}
	pv := httpx.PatchValue("2027-02-01T00:00:00Z")
	if ptr := pv.Ptr(); ptr == nil || *ptr != "2027-02-01T00:00:00Z" {
		t.Fatalf("unexpected PatchValue.Ptr(): %v", ptr)
	}
	if httpx.PatchNull[string]().Ptr() != nil || (httpx.Patch[string]{}).Ptr() != nil {
		t.Fatalf("expected nil Ptr() for null and omitted Patch")
	}
	bVal, err := json.Marshal(patchFlagBody{ExpiresAt: pv})
	if err != nil || string(bVal) != `{"expires_at":"2027-02-01T00:00:00Z"}` {
		t.Fatalf("expected PatchValue to marshal value, got %s (err=%v)", bVal, err)
	}
}
