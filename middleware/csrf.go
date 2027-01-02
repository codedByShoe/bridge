package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

// DefaultCSRFHeader is the default request header inspected when double-submit
// cookie CSRF validation is enabled via [CSRFConfig.CookieName].
const DefaultCSRFHeader = "X-CSRF-Token"

// CSRFConfig configures browser cross-origin request forgery protection using
// Go's standard [net/http.CrossOriginProtection] (Sec-Fetch-Site and Origin
// headers) with optional defense-in-depth double-submit cookie verification.
type CSRFConfig struct {
	// TrustedOrigins lists additional origins permitted to issue non-safe
	// cross-origin browser requests (for example, "https://app.example.com").
	// Invalid origins panic at startup.
	TrustedOrigins []string

	// BypassPatterns lists net/http.ServeMux route patterns exempt from CSRF
	// checks (for example, "POST /api/webhooks/").
	BypassPatterns []string

	// CookieName optionally enables defense-in-depth double-submit cookie
	// validation alongside net/http.CrossOriginProtection (for example, "csrf_token").
	// When empty (the default), CSRF uses stateless Sec-Fetch-Site / Origin checks only.
	CookieName string

	// HeaderName is the request header checked when CookieName is set.
	// Defaults to DefaultCSRFHeader ("X-CSRF-Token").
	HeaderName string

	// CookieSecure sets the Secure flag on the double-submit cookie when CookieName is set.
	CookieSecure bool
}

// CSRF protects state-changing routes against Cross-Site Request Forgery using
// net/http.CrossOriginProtection (and optional double-submit cookie checking when
// CSRFConfig.CookieName is set), rendering rejected requests as 403 *httpx.Error JSON.
func CSRF(cfg ...CSRFConfig) func(http.Handler) http.Handler {
	c := resolveOptionalConfig("CSRF", cfg)
	cop := http.NewCrossOriginProtection()

	for _, raw := range c.TrustedOrigins {
		origin := strings.TrimSpace(raw)
		if origin == "" {
			continue
		}
		if err := cop.AddTrustedOrigin(origin); err != nil {
			panic(fmt.Sprintf("middleware.CSRF: invalid TrustedOrigins entry %q: %v", raw, err))
		}
	}

	var bypassMux *http.ServeMux
	for _, raw := range c.BypassPatterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		cop.AddInsecureBypassPattern(pat)
		if bypassMux == nil {
			bypassMux = http.NewServeMux()
		}
		bypassMux.Handle(pat, http.NotFoundHandler())
	}

	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		httpx.WriteError(w, req, httpx.Forbidden("cross-origin request blocked"))
	}))

	cookieName := strings.TrimSpace(c.CookieName)
	if cookieName == "" {
		return cop.Handler
	}

	headerName := strings.TrimSpace(c.HeaderName)
	if headerName == "" {
		headerName = DefaultCSRFHeader
	}
	cookieSecure := c.CookieSecure

	return func(next http.Handler) http.Handler {
		doubleSubmit := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if bypassMux != nil {
				if _, pat := bypassMux.Handler(req); pat != "" {
					next.ServeHTTP(w, req)
					return
				}
			}

			var cookieToken string
			if ck, err := req.Cookie(cookieName); err == nil && isValidCSRFToken(ck.Value) {
				cookieToken = ck.Value
			}

			if isCSRFSafeMethod(req.Method) {
				if cookieToken == "" {
					writeCSRFCookie(w, cookieName, newCSRFToken(), cookieSecure)
				}
				next.ServeHTTP(w, req)
				return
			}

			if cookieToken == "" {
				writeCSRFCookie(w, cookieName, newCSRFToken(), cookieSecure)
				httpx.WriteError(w, req, httpx.Forbidden("CSRF token is missing or invalid"))
				return
			}

			headerToken := strings.TrimSpace(req.Header.Get(headerName))
			if subtle.ConstantTimeCompare([]byte(cookieToken), []byte(headerToken)) != 1 {
				httpx.WriteError(w, req, httpx.Forbidden("CSRF token is missing or invalid"))
				return
			}

			next.ServeHTTP(w, req)
		})

		return cop.Handler(doubleSubmit)
	}
}

func isCSRFSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func newCSRFToken() string {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func isValidCSRFToken(v string) bool {
	if len(v) != 64 {
		return false
	}
	for i := range len(v) {
		ch := v[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') && (ch < 'A' || ch > 'F') {
			return false
		}
	}
	return true
}

func writeCSRFCookie(w http.ResponseWriter, name, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}
