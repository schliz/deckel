// Package pin hashes and verifies the optional kiosk PIN of a member. Only a
// salted PBKDF2-SHA256 hash is stored, encoded as
// "pbkdf2-sha256$<iterations>$<salt b64>$<hash b64>".
package pin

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
)

const (
	// Iterations is the PBKDF2 work factor for new hashes (OWASP: 600000 for SHA-256).
	Iterations = 600_000
	// MinLen and MaxLen bound the number of PIN digits.
	MinLen = 4
	MaxLen = 6

	scheme  = "pbkdf2-sha256"
	saltLen = 16
	keyLen  = 32
	// maxIterations bounds work for hashes read from the database.
	maxIterations = 10_000_000
)

// ErrFormat is returned by Validate for a PIN that is not 4-6 digits.
var ErrFormat = errors.New("PIN muss aus 4 bis 6 Ziffern bestehen")

var b64 = base64.RawStdEncoding

// Validate reports whether p consists of 4 to 6 ASCII digits.
func Validate(p string) error {
	if len(p) < MinLen || len(p) > MaxLen {
		return ErrFormat
	}
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return ErrFormat
		}
	}
	return nil
}

// Hash returns the encoded hash of p with a fresh random salt.
func Hash(p string) (string, error) {
	return hashWith(p, Iterations)
}

func hashWith(p string, iter int) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("pin: salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, p, salt, iter, keyLen)
	if err != nil {
		return "", fmt.Errorf("pin: derive: %w", err)
	}
	return fmt.Sprintf("%s$%d$%s$%s", scheme, iter, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether p matches the encoded hash. A malformed hash never
// matches. The comparison of derived keys is constant-time.
func Verify(encoded, p string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != scheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > maxIterations {
		return false
	}
	salt, err := b64.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := b64.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, p, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}
