package httpx_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
)

type slugID string

func (s *slugID) UnmarshalText(b []byte) error {
	val := string(b)
	if !strings.HasPrefix(val, "usr_") {
		return errors.New("must start with usr_")
	}
	*s = slugID(val)
	return nil
}

type richBindInput struct {
	UserID   slugID        `path:"id"`
	Count    uint16        `query:"count" default:"5"`
	Ratio    float64       `query:"ratio" default:"1.5"`
	Active   bool          `query:"active" default:"true"`
	Timeout  time.Duration `query:"timeout" default:"2s"`
	Since    *time.Time    `query:"since"`
	Tags     []string      `query:"tag" default:"alpha,beta"`
	Scores   []int         `query:"score"`
	APIKey   string        `header:"X-API-Key" required:"true"`
	TraceID  *string       `header:"X-Trace-ID"`
	Session  string        `cookie:"sid" default:"guest"`
	RawToken *http.Cookie  `cookie:"raw_token"`
}

type richBindOutput struct {
	Body map[string]any
}

func TestInputBindingAllSourcesAndTypes(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Get("/users/{id}", func(ctx context.Context, in *richBindInput) (*richBindOutput, error) {
		hasRawCookie := in.RawToken != nil && in.RawToken.Value == "tok123"
		var trace string
		if in.TraceID != nil {
			trace = *in.TraceID
		}
		var sinceYear int
		if in.Since != nil {
			sinceYear = in.Since.Year()
		}
		return &richBindOutput{
			Body: map[string]any{
				"user_id":    string(in.UserID),
				"count":      in.Count,
				"ratio":      in.Ratio,
				"active":     in.Active,
				"timeout_ms": in.Timeout.Milliseconds(),
				"since_year": sinceYear,
				"tags":       in.Tags,
				"scores":     in.Scores,
				"api_key":    in.APIKey,
				"trace_id":   trace,
				"session":    in.Session,
				"raw_cookie": hasRawCookie,
			},
		}, nil
	})

	req := httptest.NewRequest(
		http.MethodGet,
		"/users/usr_42?count=12&ratio=2.25&active=false&timeout=250ms&since=2026-05-01T10:00:00Z&tag=go&tag=svelte&score=10&score=20",
		nil,
	)
	req.Header.Set("X-API-Key", "secret")
	req.Header.Set("X-Trace-ID", "tr-99")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "sess_abc"})
	req.AddCookie(&http.Cookie{Name: "raw_token", Value: "tok123"})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["user_id"] != "usr_42" || got["timeout_ms"] != float64(250) || got["since_year"] != float64(2026) || got["raw_cookie"] != true {
		t.Fatalf("unexpected bound values: %+v", got)
	}

	// Also verify defaults when optional query/cookies are omitted
	reqDefaults := httptest.NewRequest(http.MethodGet, "/users/usr_99", nil)
	reqDefaults.Header.Set("X-API-Key", "secret")
	recDefaults := httptest.NewRecorder()
	r.ServeHTTP(recDefaults, reqDefaults)
	if recDefaults.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200: %s", recDefaults.Code, recDefaults.Body.String())
	}
	var gotDef map[string]any
	if err := json.Unmarshal(recDefaults.Body.Bytes(), &gotDef); err != nil {
		t.Fatalf("unmarshal defaults: %v", err)
	}
	if gotDef["session"] != "guest" || gotDef["count"] != float64(5) || gotDef["timeout_ms"] != float64(2000) {
		t.Fatalf("unexpected defaults: %+v", gotDef)
	}
}

func TestInputBindingAggregatesParseAndRequiredErrors(t *testing.T) {
	t.Parallel()

	r := httpx.New()
	r.Get("/users/{id}", func(ctx context.Context, in *richBindInput) (*httpx.Empty, error) {
		return nil, nil
	})

	// Invalid TextUnmarshaler id, invalid uint16 count, invalid score[1], and missing required X-API-Key header
	req := httptest.NewRequest(http.MethodGet, "/users/badid?count=-3&score=1&score=nope", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got status %d, want 400", rec.Code)
	}
	var httpErr httpx.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &httpErr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(httpErr.Errors) != 4 {
		t.Fatalf("got %d errors (%+v), want 4", len(httpErr.Errors), httpErr.Errors)
	}
}

type strictPayloadInput struct {
	Body struct {
		Name string `json:"name"`
	}
}

func TestJSONBodyStrictUnknownFieldsMediaTypeAndLimits(t *testing.T) {
	t.Parallel()

	r := httpx.New(httpx.WithMaxBodyBytes(64))
	r.Post("/strict", func(ctx context.Context, in *strictPayloadInput) (*httpx.Empty, error) {
		return nil, nil
	})
	r.Post("/tiny", func(ctx context.Context, in *strictPayloadInput) (*httpx.Empty, error) {
		return nil, nil
	}, httpx.WithRouteMaxBodyBytes(12))

	// 1. Unknown JSON member rejected by default with exact field location
	reqUnknown := httptest.NewRequest(http.MethodPost, "/strict", strings.NewReader(`{"name":"ok","extra":true}`))
	reqUnknown.Header.Set("Content-Type", "application/json")
	recUnknown := httptest.NewRecorder()
	r.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown field, got %d: %s", recUnknown.Code, recUnknown.Body.String())
	}
	var errUnknown httpx.Error
	_ = json.Unmarshal(recUnknown.Body.Bytes(), &errUnknown)
	if len(errUnknown.Errors) != 1 || errUnknown.Errors[0].Location != "body.extra" {
		t.Fatalf("expected body.extra location, got %+v", errUnknown.Errors)
	}

	// 2. Missing required non-pointer Body
	recEmpty := httptest.NewRecorder()
	r.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/strict", nil))
	if recEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing required body, got %d", recEmpty.Code)
	}

	// 3. Malformed JSON syntax
	recBadJSON := httptest.NewRecorder()
	r.ServeHTTP(recBadJSON, httptest.NewRequest(http.MethodPost, "/strict", strings.NewReader(`{"name":`)))
	if recBadJSON.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed JSON, got %d", recBadJSON.Code)
	}

	// 4. Unsupported Content-Type -> 415
	reqPlain := httptest.NewRequest(http.MethodPost, "/strict", strings.NewReader(`{"name":"ok"}`))
	reqPlain.Header.Set("Content-Type", "text/plain")
	recPlain := httptest.NewRecorder()
	r.ServeHTTP(recPlain, reqPlain)
	if recPlain.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", recPlain.Code)
	}

	// 5. Route body size override -> 413 Content Too Large
	reqBig := httptest.NewRequest(http.MethodPost, "/tiny", strings.NewReader(`{"name":"exceeds-12-bytes"}`))
	recBig := httptest.NewRecorder()
	r.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", recBig.Code, recBig.Body.String())
	}

	// 6. WithAllowUnknownFields opt-out accepts unknown JSON members
	rLoose := httpx.New(httpx.WithAllowUnknownFields())
	rLoose.Post("/loose", func(ctx context.Context, in *strictPayloadInput) (*httpx.Empty, error) {
		if in.Body.Name != "ok" {
			t.Errorf("got name %q, want ok", in.Body.Name)
		}
		return nil, nil
	})
	recLoose := httptest.NewRecorder()
	rLoose.ServeHTTP(recLoose, httptest.NewRequest(http.MethodPost, "/loose", strings.NewReader(`{"name":"ok","extra":true}`)))
	if recLoose.Code != http.StatusNoContent {
		t.Fatalf("expected 204 with WithAllowUnknownFields, got %d: %s", recLoose.Code, recLoose.Body.String())
	}
}

type webhookInput struct {
	Signature string `header:"X-Signature" required:"true"`
	RawBody   []byte `required:"true"`
}

func TestRawBodyWebhookBinding(t *testing.T) {
	t.Parallel()

	payload := []byte(`{"event":"invoice.paid"}`)
	r := httpx.New()
	r.Post("/webhooks", func(ctx context.Context, in *webhookInput) (*httpx.Empty, error) {
		if !bytes.Equal(in.RawBody, payload) || in.Signature != "sha256=abc" {
			return nil, httpx.Unauthorized("bad signature")
		}
		return nil, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/webhooks", bytes.NewReader(payload))
	req.Header.Set("X-Signature", "sha256=abc")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d, want 204: %s", rec.Code, rec.Body.String())
	}

	// Missing required RawBody returns 400
	reqEmpty := httptest.NewRequest(http.MethodPost, "/webhooks", nil)
	reqEmpty.Header.Set("X-Signature", "sha256=abc")
	recEmpty := httptest.NewRecorder()
	r.ServeHTTP(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", recEmpty.Code)
	}
}

func TestRegistrationPanicsOnInvalidStructContracts(t *testing.T) {
	t.Parallel()

	mustPanic := func(name string, fn func()) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Fatalf("expected registration panic for %s, but did not panic", name)
				}
			}()
			fn()
		})
	}

	mustPanic("pointer input type", func() {
		r := httpx.New()
		r.Get("/x", func(ctx context.Context, in **httpx.Empty) (*httpx.Empty, error) { return nil, nil })
	})

	mustPanic("mismatched path tag", func() {
		type badPath struct {
			ID int `path:"user_id"`
		}
		r := httpx.New()
		r.Get("/users/{id}", func(ctx context.Context, in *badPath) (*httpx.Empty, error) { return nil, nil })
	})

	mustPanic("invalid int default", func() {
		type badDefault struct {
			Page int `query:"page" default:"not_an_int"`
		}
		r := httpx.New()
		r.Get("/users", func(ctx context.Context, in *badDefault) (*httpx.Empty, error) { return nil, nil })
	})

	mustPanic("required combined with default", func() {
		type conflictingTags struct {
			Q string `query:"q" required:"true" default:"abc"`
		}
		r := httpx.New()
		r.Get("/search", func(ctx context.Context, in *conflictingTags) (*httpx.Empty, error) { return nil, nil })
	})

	mustPanic("both Body and RawBody", func() {
		type dualBody struct {
			Body    struct{ A int }
			RawBody []byte
		}
		r := httpx.New()
		r.Post("/dual", func(ctx context.Context, in *dualBody) (*httpx.Empty, error) { return nil, nil })
	})
}
