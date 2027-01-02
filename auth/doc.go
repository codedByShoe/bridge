// Package auth provides zero-dependency password hashing, opaque SHA-256
// session tokens, HttpOnly session cookie management, and typed [httpx]
// authentication and authorization guards built strictly on the Go standard library.
//
// # Password Hashing & Timing-Safe Login
//
// [HashPassword] derives salted PBKDF2-HMAC-SHA256 hashes (600,000 iterations by
// default) encoded as self-describing single-column strings:
//
//	hash, err := auth.HashPassword(plaintext)
//	// "pbkdf2-sha256$600000$<base64url-salt>$<base64url-key>"
//
// Passing an empty encodedHash ("") to [VerifyPassword]—for example, when a
// database user lookup returns [database/sql.ErrNoRows]—automatically performs a
// full dummy PBKDF2 derivation and returns (false, nil), preventing email
// enumeration via response-latency side channels.
//
// # Opaque Session Tokens & Cookies
//
// [NewToken] generates a 256-bit cryptographically random URL-safe raw token
// alongside its 64-character SHA-256 hex digest so raw session tokens are never
// stored in your database:
//
//	tok, err := auth.NewToken()
//	// Persist tok.Hash in SQL; send cookie.Issue(tok.Raw, expiresAt) to the client.
//
// # Typed Guards with httpx
//
// Pair [SessionGuard] and [Require] with any application user or session struct:
//
//	cookie := auth.NewSessionCookie(auth.CookieConfig{
//		Name:   "app_session",
//		Secure: true,
//	})
//
//	requireAuth := auth.SessionGuard(cookie, func(ctx context.Context, tokenHash string) (User, error) {
//		return queries.GetActiveSessionUser(ctx, tokenHash)
//	})
//
//	requireAdmin := auth.Require("admin role required", func(u User) bool {
//		return u.Role == RoleAdmin
//	})
//
//	authed := api.Group("", requireAuth)
//	authed.Get("/me", currentUser)
//	authed.Post("/flags", createFlag, httpx.WithMiddleware(requireAdmin))
package auth
