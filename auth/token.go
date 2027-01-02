package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// DefaultTokenBytes is the cryptographic random byte length (32 bytes / 256 bits) used by NewToken.
const DefaultTokenBytes = 32

// TokenPair holds a newly generated raw client token alongside its SHA-256 hex digest.
type TokenPair struct {
	// Raw is the 43-character URL-safe base64 token sent once to the client.
	// Never persist Raw in your database.
	Raw string

	// Hash is the 64-character lowercase SHA-256 hex digest stored in your sessions table.
	Hash string
}

// NewToken generates a 256-bit cryptographically random URL-safe token and its SHA-256 hex digest.
func NewToken() (TokenPair, error) {
	var raw [DefaultTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return TokenPair{}, fmt.Errorf("auth: generate random token: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw[:])
	return TokenPair{
		Raw:  encoded,
		Hash: HashToken(encoded),
	}, nil
}

// HashToken returns the 64-character lowercase SHA-256 hex digest of rawToken
// (returning "" if rawToken is empty).
func HashToken(rawToken string) string {
	if rawToken == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// EqualTokens compares two non-empty secret token strings in constant time.
func EqualTokens(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
