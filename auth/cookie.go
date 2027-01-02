package auth

import (
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultSessionCookieName is the default HttpOnly cookie name used by NewSessionCookie.
	DefaultSessionCookieName = "bridge_session"

	// DefaultSessionTTL is the default session cookie lifetime (24 hours).
	DefaultSessionTTL = 24 * time.Hour
)

// CookieConfig configures a SessionCookie manager created with NewSessionCookie.
type CookieConfig struct {
	// Name is the HTTP cookie name (for example, "myapp_session").
	// Defaults to DefaultSessionCookieName ("bridge_session").
	Name string

	// Path scopes the cookie URL path. Defaults to "/".
	Path string

	// Domain optionally scopes the cookie host domain.
	Domain string

	// TTL is the session lifetime used when expiresAt is zero in Issue.
	// Defaults to DefaultSessionTTL (24h).
	TTL time.Duration

	// Secure sets the Secure attribute (enable in production over HTTPS).
	Secure bool

	// SameSite controls cross-site cookie delivery. Defaults to http.SameSiteLaxMode.
	SameSite http.SameSite
}

// SessionCookie reads, issues, and clears HttpOnly session cookies with consistent attributes.
type SessionCookie struct {
	name     string
	path     string
	domain   string
	ttl      time.Duration
	secure   bool
	sameSite http.SameSite
}

// NewSessionCookie constructs an immutable SessionCookie manager.
func NewSessionCookie(cfg ...CookieConfig) SessionCookie {
	if len(cfg) > 1 {
		panic("auth.NewSessionCookie: expected at most one CookieConfig struct")
	}
	var c CookieConfig
	if len(cfg) == 1 {
		c = cfg[0]
	}

	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = DefaultSessionCookieName
	}

	path := strings.TrimSpace(c.Path)
	if path == "" {
		path = "/"
	}

	ttl := c.TTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}

	sameSite := c.SameSite
	if sameSite == 0 {
		sameSite = http.SameSiteLaxMode
	}

	return SessionCookie{
		name:     name,
		path:     path,
		domain:   strings.TrimSpace(c.Domain),
		ttl:      ttl,
		secure:   c.Secure,
		sameSite: sameSite,
	}
}

// Name returns the configured HTTP cookie name.
func (c SessionCookie) Name() string {
	return c.resolved().name
}

// TTL returns the configured session lifetime.
func (c SessionCookie) TTL() time.Duration {
	return c.resolved().ttl
}

// Read extracts a non-empty raw session token from req.
func (c SessionCookie) Read(req *http.Request) (string, bool) {
	if req == nil {
		return "", false
	}
	rc := c.resolved()
	ck, err := req.Cookie(rc.name)
	if err != nil || ck.Value == "" {
		return "", false
	}
	return ck.Value, true
}

// ReadHash extracts the session cookie from req and returns its 64-character
// SHA-256 hex digest, ready for direct sqlc database lookup.
func (c SessionCookie) ReadHash(req *http.Request) (string, bool) {
	raw, ok := c.Read(req)
	if !ok {
		return "", false
	}
	return HashToken(raw), true
}

// Issue returns an HttpOnly *http.Cookie for rawToken expiring at expiresAt
// (defaulting to time.Now().UTC().Add(c.TTL()) when expiresAt.IsZero()).
// Assign it directly to an *http.Cookie field on any httpx Output struct.
func (c SessionCookie) Issue(rawToken string, expiresAt time.Time) *http.Cookie {
	rc := c.resolved()
	exp := expiresAt.UTC()
	if exp.IsZero() {
		exp = time.Now().UTC().Add(rc.ttl)
	}
	return &http.Cookie{
		Name:     rc.name,
		Value:    rawToken,
		Path:     rc.path,
		Domain:   rc.domain,
		Expires:  exp,
		HttpOnly: true,
		Secure:   rc.secure,
		SameSite: rc.sameSite,
	}
}

// Clear returns an expired Max-Age=-1 *http.Cookie with matching Name, Path,
// Domain, Secure, and SameSite attributes to delete the session cookie in the browser.
func (c SessionCookie) Clear() *http.Cookie {
	rc := c.resolved()
	return &http.Cookie{
		Name:     rc.name,
		Value:    "",
		Path:     rc.path,
		Domain:   rc.domain,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   rc.secure,
		SameSite: rc.sameSite,
	}
}

func (c SessionCookie) resolved() SessionCookie {
	if c.name != "" && c.path != "" && c.ttl > 0 && c.sameSite != 0 {
		return c
	}
	return NewSessionCookie(CookieConfig{
		Name:     c.name,
		Path:     c.path,
		Domain:   c.domain,
		TTL:      c.ttl,
		Secure:   c.secure,
		SameSite: c.sameSite,
	})
}
