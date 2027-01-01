package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

// CSRFConfig configures browser cross-origin request forgery protection using
// Go's standard net/http.CrossOriginProtection (Sec-Fetch-Site and Origin headers).
type CSRFConfig struct {
	// TrustedOrigins lists additional origins permitted to issue non-safe
	// cross-origin browser requests (for example, "https://app.example.com").
	// Invalid origins panic at startup.
	TrustedOrigins []string

	// BypassPatterns lists net/http.ServeMux route patterns exempt from CSRF
	// checks (for example, "POST /api/webhooks/").
	BypassPatterns []string
}

// CSRF protects state-changing routes against Cross-Site Request Forgery using
// net/http.CrossOriginProtection, rendering rejected requests as 403 *httpx.Error JSON.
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

	for _, raw := range c.BypassPatterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		cop.AddInsecureBypassPattern(pat)
	}

	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writeHTTPError(w, req, httpx.Forbidden("cross-origin request blocked"))
	}))

	return cop.Handler
}
