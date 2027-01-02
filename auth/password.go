package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const (
	// DefaultPasswordIterations is the OWASP PBKDF2-HMAC-SHA256 work factor for new password hashes.
	DefaultPasswordIterations = 600_000

	// MinPasswordIterations is the minimum allowed PBKDF2 work factor when using HashPasswordWithIterations.
	MinPasswordIterations = 1_000

	// MaxPasswordBytes bounds plaintext password length to prevent CPU and memory DoS payloads.
	MaxPasswordBytes = 1024
)

var (
	// ErrInvalidPassword reports an empty password or one exceeding MaxPasswordBytes.
	ErrInvalidPassword = errors.New("auth: password must be between 1 and 1024 bytes")

	// ErrMalformedHash reports an encoded password hash string that cannot be parsed.
	ErrMalformedHash = errors.New("auth: malformed password hash")
)

// HashPassword derives a salted PBKDF2-HMAC-SHA256 hash using DefaultPasswordIterations
// and returns it encoded as "pbkdf2-sha256$<iterations>$<base64url-salt>$<base64url-key>".
func HashPassword(password string) (string, error) {
	return HashPasswordWithIterations(password, DefaultPasswordIterations)
}

// HashPasswordWithIterations derives a salted PBKDF2-HMAC-SHA256 hash using a custom
// iteration count (must be between MinPasswordIterations and 10,000,000).
func HashPasswordWithIterations(password string, iterations int) (string, error) {
	if password == "" || len(password) > MaxPasswordBytes {
		return "", ErrInvalidPassword
	}
	if iterations < MinPasswordIterations || iterations > maxPasswordIterations {
		return "", fmt.Errorf("auth: iterations must be between %d and %d", MinPasswordIterations, maxPasswordIterations)
	}

	var salt [passwordSaltBytes]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", fmt.Errorf("auth: generate password salt: %w", err)
	}

	dk, err := pbkdf2.Key(sha256.New, password, salt[:], iterations, passwordKeyBytes)
	if err != nil {
		return "", fmt.Errorf("auth: derive password key: %w", err)
	}

	return strings.Join([]string{
		passwordScheme,
		strconv.Itoa(iterations),
		rawB64URL.EncodeToString(salt[:]),
		rawB64URL.EncodeToString(dk),
	}, "$"), nil
}

// VerifyPassword compares password against an encoded hash in constant time.
//
// When encodedHash is "" (for example, when looking up a user by email returned
// sql.ErrNoRows), VerifyPassword automatically performs a full DefaultPasswordIterations
// dummy PBKDF2 derivation and returns (false, nil) so unknown accounts cannot be
// distinguished by response latency.
func VerifyPassword(encodedHash, password string) (bool, error) {
	if encodedHash == "" {
		ConsumeDummyPassword(password)
		return false, nil
	}

	iterations, salt, wantKey, err := parseEncodedPasswordHash(encodedHash)
	if err != nil {
		return false, err
	}

	if password == "" || len(password) > MaxPasswordBytes {
		got, deriveErr := pbkdf2.Key(sha256.New, invalidBoundsPlaceholder, salt, iterations, len(wantKey))
		if deriveErr == nil {
			_ = subtle.ConstantTimeCompare(got, wantKey)
		}
		return false, nil
	}

	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(wantKey))
	if err != nil {
		return false, fmt.Errorf("auth: derive password key: %w", err)
	}
	return subtle.ConstantTimeCompare(got, wantKey) == 1, nil
}

// ConsumeDummyPassword performs a full DefaultPasswordIterations dummy PBKDF2
// derivation to equalize login timing when a user record does not exist.
func ConsumeDummyPassword(password string) {
	dummyOnce.Do(initDummyMaterial)
	candidate := password
	if candidate == "" || len(candidate) > MaxPasswordBytes {
		candidate = invalidBoundsPlaceholder
	}
	got, err := pbkdf2.Key(sha256.New, candidate, dummySalt[:], DefaultPasswordIterations, passwordKeyBytes)
	if err == nil {
		_ = subtle.ConstantTimeCompare(got, dummyKey[:])
	}
}

// NeedsRehash reports whether encodedHash cannot be parsed or uses fewer iterations
// than targetIterations (defaulting to DefaultPasswordIterations when omitted).
func NeedsRehash(encodedHash string, targetIterations ...int) bool {
	if len(targetIterations) > 1 {
		panic("auth.NeedsRehash: expected at most one targetIterations argument")
	}
	target := DefaultPasswordIterations
	if len(targetIterations) == 1 && targetIterations[0] > 0 {
		target = targetIterations[0]
	}

	iterations, _, wantKey, err := parseEncodedPasswordHash(encodedHash)
	if err != nil {
		return true
	}
	return iterations < target || len(wantKey) < passwordKeyBytes
}

const (
	passwordScheme           = "pbkdf2-sha256"
	passwordSaltBytes        = 16
	passwordKeyBytes         = 32
	maxPasswordIterations    = 10_000_000
	invalidBoundsPlaceholder = "bridge-invalid-password-bounds"
)

var (
	rawB64URL = base64.RawURLEncoding

	dummyOnce sync.Once
	dummySalt [passwordSaltBytes]byte
	dummyKey  [passwordKeyBytes]byte
)

func initDummyMaterial() {
	_, _ = rand.Read(dummySalt[:])
	_, _ = rand.Read(dummyKey[:])
}

func parseEncodedPasswordHash(encoded string) (iterations int, salt, key []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		return 0, nil, nil, ErrMalformedHash
	}

	iterations, convErr := strconv.Atoi(parts[1])
	if convErr != nil || iterations < 1 || iterations > maxPasswordIterations {
		return 0, nil, nil, ErrMalformedHash
	}

	salt, saltErr := rawB64URL.DecodeString(parts[2])
	if saltErr != nil || len(salt) < 8 || len(salt) > 64 {
		return 0, nil, nil, ErrMalformedHash
	}

	key, keyErr := rawB64URL.DecodeString(parts[3])
	if keyErr != nil || len(key) < 16 || len(key) > 128 {
		return 0, nil, nil, ErrMalformedHash
	}

	return iterations, salt, key, nil
}
