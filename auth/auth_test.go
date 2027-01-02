package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/auth"
	"github.com/codedbyshoe/bridge/httpx"
)

func TestPasswordHashingDummyGuardBoundsAndNeedsRehash(t *testing.T) {
	t.Parallel()

	// 1. Default 600k round-trip and NeedsRehash
	encoded, err := auth.HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(encoded, "pbkdf2-sha256$600000$") {
		t.Fatalf("unexpected encoded hash prefix: %q", encoded)
	}
	if auth.NeedsRehash(encoded) {
		t.Fatalf("fresh default hash should not report NeedsRehash")
	}
	if !auth.NeedsRehash(encoded, 900_000) {
		t.Fatalf("expected NeedsRehash when targetIterations exceeds stored count")
	}

	ok, err := auth.VerifyPassword(encoded, "correct-horse-battery-staple")
	if err != nil || !ok {
		t.Fatalf("VerifyPassword valid failed: ok=%v err=%v", ok, err)
	}

	okWrong, err := auth.VerifyPassword(encoded, "wrong-password")
	if err != nil || okWrong {
		t.Fatalf("VerifyPassword wrong password got ok=%v err=%v, want false, nil", okWrong, err)
	}

	// 2. Fast custom iteration count for seed/test fixtures
	fastHash, err := auth.HashPasswordWithIterations("seed-pass", auth.MinPasswordIterations)
	if err != nil {
		t.Fatalf("HashPasswordWithIterations failed: %v", err)
	}
	if !auth.NeedsRehash(fastHash) {
		t.Fatalf("expected MinPasswordIterations hash to report NeedsRehash against 600k default")
	}
	if okFast, fastErr := auth.VerifyPassword(fastHash, "seed-pass"); fastErr != nil || !okFast {
		t.Fatalf("VerifyPassword fastHash failed: ok=%v err=%v", okFast, fastErr)
	}

	// 3. Password length bounds (empty and > 1024 bytes)
	if _, err := auth.HashPassword(""); !errors.Is(err, auth.ErrInvalidPassword) {
		t.Fatalf("expected ErrInvalidPassword on empty password, got %v", err)
	}
	oversized := strings.Repeat("x", auth.MaxPasswordBytes+1)
	if _, err := auth.HashPassword(oversized); !errors.Is(err, auth.ErrInvalidPassword) {
		t.Fatalf("expected ErrInvalidPassword on >1024B password, got %v", err)
	}
	if okOver, overErr := auth.VerifyPassword(fastHash, oversized); overErr != nil || okOver {
		t.Fatalf("expected (false, nil) when verifying oversized password, got ok=%v err=%v", okOver, overErr)
	}

	// 4. Malformed stored hashes return ErrMalformedHash
	for _, bad := range []string{
		"bcrypt$12$abc$def",
		"pbkdf2-sha256$notanumber$aaaaaaaaaaaa$aaaaaaaaaaaaaaaaaaaaaaaa",
		"pbkdf2-sha256$0$aaaaaaaaaaaa$aaaaaaaaaaaaaaaaaaaaaaaa",
		"pbkdf2-sha256$1000$short$aaaaaaaaaaaaaaaaaaaaaaaa",
		"pbkdf2-sha256$1000$aaaaaaaaaaaaaaaaaaaaaa$short",
		"pbkdf2-sha256$1000$@@@$@@@",
	} {
		if _, badErr := auth.VerifyPassword(bad, "pw"); !errors.Is(badErr, auth.ErrMalformedHash) {
			t.Fatalf("VerifyPassword(%q) got err=%v, want ErrMalformedHash", bad, badErr)
		}
		if !auth.NeedsRehash(bad) {
			t.Fatalf("expected NeedsRehash(%q) to be true", bad)
		}
	}

	// 5. Empty encodedHash ("") runs dummy derivation concurrently without race or error
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			matched, dummyErr := auth.VerifyPassword("", "unknown-user-attempt")
			if dummyErr != nil || matched {
				t.Errorf("dummy VerifyPassword got matched=%v err=%v, want false, nil", matched, dummyErr)
			}
		})
	}
	wg.Wait()
}

func TestOpaqueTokensAndSessionCookies(t *testing.T) {
	t.Parallel()

	t1, err := auth.NewToken()
	if err != nil {
		t.Fatalf("NewToken failed: %v", err)
	}
	t2, err := auth.NewToken()
	if err != nil {
		t.Fatalf("NewToken second call failed: %v", err)
	}

	if len(t1.Raw) != 43 || len(t1.Hash) != 64 {
		t.Fatalf("unexpected token dimensions: raw=%d (%q) hash=%d (%q)", len(t1.Raw), t1.Raw, len(t1.Hash), t1.Hash)
	}
	if t1.Raw == t2.Raw || t1.Hash == t2.Hash {
		t.Fatalf("expected distinct random tokens")
	}
	if auth.HashToken(t1.Raw) != t1.Hash || auth.HashToken("") != "" {
		t.Fatalf("unexpected HashToken behavior")
	}
	if !auth.EqualTokens(t1.Hash, auth.HashToken(t1.Raw)) || auth.EqualTokens(t1.Hash, t2.Hash) || auth.EqualTokens("", "") {
		t.Fatalf("unexpected EqualTokens behavior")
	}

	// Zero-value SessionCookie falls back safely to defaults
	var zeroCookie auth.SessionCookie
	if zeroCookie.Name() != auth.DefaultSessionCookieName || zeroCookie.TTL() != auth.DefaultSessionTTL {
		t.Fatalf("unexpected zero SessionCookie defaults: name=%q ttl=%v", zeroCookie.Name(), zeroCookie.TTL())
	}

	sc := auth.NewSessionCookie(auth.CookieConfig{
		Name:     "gatehouse_session",
		Path:     "/api",
		Domain:   "example.com",
		TTL:      12 * time.Hour,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})

	exp := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	issued := sc.Issue(t1.Raw, exp)
	if issued.Name != "gatehouse_session" ||
		issued.Value != t1.Raw ||
		issued.Path != "/api" ||
		issued.Domain != "example.com" ||
		!issued.HttpOnly ||
		!issued.Secure ||
		issued.SameSite != http.SameSiteStrictMode ||
		!issued.Expires.Equal(exp) {
		t.Fatalf("unexpected issued cookie: %+v", issued)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.AddCookie(issued)
	gotRaw, ok := sc.Read(req)
	if !ok || gotRaw != t1.Raw {
		t.Fatalf("Read got (%q, %v), want (%q, true)", gotRaw, ok, t1.Raw)
	}
	gotHash, ok := sc.ReadHash(req)
	if !ok || gotHash != t1.Hash {
		t.Fatalf("ReadHash got (%q, %v), want (%q, true)", gotHash, ok, t1.Hash)
	}

	cleared := sc.Clear()
	if cleared.Name != issued.Name ||
		cleared.Path != issued.Path ||
		cleared.Domain != issued.Domain ||
		cleared.MaxAge != -1 ||
		cleared.Value != "" ||
		!cleared.HttpOnly ||
		!cleared.Secure ||
		cleared.SameSite != http.SameSiteStrictMode {
		t.Fatalf("Clear attributes did not match Issue attributes: %+v", cleared)
	}
}

type testUser struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
}

type serviceAccount struct {
	ClientID string
}

type createItemInput struct {
	Body struct {
		Name string `json:"name"`
	}
}

func (in *createItemInput) Validate(v *httpx.Validator) {
	v.Check(strings.TrimSpace(in.Body.Name) != "", "body.name", "name is required")
}

type loginOutput struct {
	Session *http.Cookie
	Body    testUser
}

type logoutOutput struct {
	Session *http.Cookie
}

func TestSessionGuardRequireAndPrincipalContextIsolation(t *testing.T) {
	t.Parallel()

	// Distinct generic principal types never collide in the same context
	ctx := auth.WithPrincipal(context.Background(), testUser{ID: 7, Role: "operator"})
	ctx = auth.WithPrincipal(ctx, serviceAccount{ClientID: "svc_1"})

	if u := auth.MustPrincipal[testUser](ctx); u.ID != 7 || u.Role != "operator" {
		t.Fatalf("unexpected testUser principal: %+v", u)
	}
	if s := auth.MustPrincipal[serviceAccount](ctx); s.ClientID != "svc_1" {
		t.Fatalf("unexpected serviceAccount principal: %+v", s)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	cookie := auth.NewSessionCookie(auth.CookieConfig{
		Name:   "app_session",
		Secure: true,
	})

	var mu sync.Mutex
	sessions := make(map[string]testUser)
	brokenHash := auth.HashToken("trigger-db-error")

	requireAuth := auth.SessionGuard(cookie, func(ctx context.Context, tokenHash string) (testUser, error) {
		if tokenHash == brokenHash {
			return testUser{}, errors.New("postgres connection reset by peer")
		}
		mu.Lock()
		u, ok := sessions[tokenHash]
		mu.Unlock()
		if !ok {
			return testUser{}, sql.ErrNoRows
		}
		return u, nil
	})

	requireOperator := auth.Require("operator role required", func(u testUser) bool {
		return u.Role == "operator"
	})

	r := httpx.New(httpx.WithLogger(logger))
	api := r.Group("/api/v1")

	api.Post("/login/{role}", func(ctx context.Context, in *struct {
		Role string `path:"role"`
	}) (*loginOutput, error) {
		tok, err := auth.NewToken()
		if err != nil {
			return nil, err
		}
		u := testUser{ID: 42, Role: in.Role}
		mu.Lock()
		sessions[tok.Hash] = u
		mu.Unlock()
		return &loginOutput{
			Session: cookie.Issue(tok.Raw, time.Time{}),
			Body:    u,
		}, nil
	})

	authed := api.Group("", requireAuth)
	authed.Get("/me", func(ctx context.Context, _ *httpx.Empty) (*struct{ Body testUser }, error) {
		u := auth.MustPrincipal[testUser](ctx)
		return &struct{ Body testUser }{Body: u}, nil
	})
	authed.Post("/items", func(ctx context.Context, in *createItemInput) (*struct{ Body string }, error) {
		u := auth.MustPrincipal[testUser](ctx)
		return &struct{ Body string }{Body: u.Role + ":" + in.Body.Name}, nil
	}, httpx.WithMiddleware(requireOperator))
	authed.Post("/logout", func(ctx context.Context, _ *httpx.Empty) (*logoutOutput, error) {
		if tokenHash, ok := cookie.ReadHash(httpx.RequestFromContext(ctx)); ok {
			mu.Lock()
			delete(sessions, tokenHash)
			mu.Unlock()
		}
		return &logoutOutput{Session: cookie.Clear()}, nil
	})

	// 1. Unauthenticated POST with invalid body returns 401 BEFORE 422 validation
	reqNoCookie := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{}`))
	reqNoCookie.Header.Set("Content-Type", "application/json")
	recNoCookie := httptest.NewRecorder()
	r.ServeHTTP(recNoCookie, reqNoCookie)
	if recNoCookie.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before body validation, got %d: %s", recNoCookie.Code, recNoCookie.Body.String())
	}

	// 2. Unknown token returns 401 via sql.ErrNoRows mapping
	reqUnknown := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqUnknown.AddCookie(&http.Cookie{Name: "app_session", Value: "unknown-token"})
	recUnknown := httptest.NewRecorder()
	r.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unknown session token, got %d", recUnknown.Code)
	}

	// 3. DB error in ResolveSessionFunc logs 500 cause without leaking to response
	reqDBErr := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqDBErr.AddCookie(&http.Cookie{Name: "app_session", Value: "trigger-db-error"})
	recDBErr := httptest.NewRecorder()
	r.ServeHTTP(recDBErr, reqDBErr)
	if recDBErr.Code != http.StatusInternalServerError || strings.Contains(recDBErr.Body.String(), "postgres") {
		t.Fatalf("expected masked 500 response, got code=%d body=%s", recDBErr.Code, recDBErr.Body.String())
	}
	if !strings.Contains(logBuf.String(), "postgres connection reset by peer") {
		t.Fatalf("expected 500 cause in router slog output, got %s", logBuf.String())
	}

	// 4. Viewer login succeeds for /me, but fails Require on /items with 403 BEFORE 422 validation
	recViewerLogin := httptest.NewRecorder()
	r.ServeHTTP(recViewerLogin, httptest.NewRequest(http.MethodPost, "/api/v1/login/viewer", nil))
	viewerCookie := recViewerLogin.Result().Cookies()[0]

	reqViewerCreate := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{}`))
	reqViewerCreate.Header.Set("Content-Type", "application/json")
	reqViewerCreate.AddCookie(viewerCookie)
	recViewerCreate := httptest.NewRecorder()
	r.ServeHTTP(recViewerCreate, reqViewerCreate)
	if recViewerCreate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before 422 validation for viewer, got %d: %s", recViewerCreate.Code, recViewerCreate.Body.String())
	}

	// 5. Operator login passes SessionGuard + Require and clears session cleanly on logout
	recOpLogin := httptest.NewRecorder()
	r.ServeHTTP(recOpLogin, httptest.NewRequest(http.MethodPost, "/api/v1/login/operator", nil))
	opCookie := recOpLogin.Result().Cookies()[0]

	reqOpCreate := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{"name":"flag_a"}`))
	reqOpCreate.Header.Set("Content-Type", "application/json")
	reqOpCreate.AddCookie(opCookie)
	recOpCreate := httptest.NewRecorder()
	r.ServeHTTP(recOpCreate, reqOpCreate)
	if recOpCreate.Code != http.StatusOK || strings.TrimSpace(recOpCreate.Body.String()) != "operator:flag_a" {
		t.Fatalf("unexpected operator POST response: code=%d body=%s", recOpCreate.Code, recOpCreate.Body.String())
	}

	reqLogout := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
	reqLogout.AddCookie(opCookie)
	recLogout := httptest.NewRecorder()
	r.ServeHTTP(recLogout, reqLogout)
	if recLogout.Code != http.StatusNoContent || recLogout.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("expected 204 with MaxAge=-1 cleared cookie, got code=%d cookies=%+v", recLogout.Code, recLogout.Result().Cookies())
	}

	reqReplay := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqReplay.AddCookie(opCookie)
	recReplay := httptest.NewRecorder()
	r.ServeHTTP(recReplay, reqReplay)
	if recReplay.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed session after logout, got %d", recReplay.Code)
	}
}
