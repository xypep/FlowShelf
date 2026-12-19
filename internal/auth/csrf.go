package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// CSRF protection uses a signed double-submit pattern:
//
//   - every visitor gets a random, HttpOnly cookie (the CSRF secret);
//   - pages embed token = HMAC(serverKey, secret);
//   - a state-changing request must send that token back in a form field or
//     header.
//
// Another site can neither read the cookie nor the page, and without the
// server key it cannot compute a matching token even if it manages to plant a
// cookie of its own.

// NewCSRFSecret returns a fresh random value for the CSRF cookie.
func NewCSRFSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate csrf secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// ValidCSRFSecret reports whether a cookie value has the shape NewCSRFSecret produces.
func ValidCSRFSecret(secret string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(secret)
	return err == nil && len(raw) == 32
}

// CSRFToken derives the token that pages embed for the given cookie secret.
func CSRFToken(serverKey, secret string) string {
	mac := hmac.New(sha256.New, []byte(serverKey))
	mac.Write([]byte("flowshelf-csrf:" + secret))
	return hex.EncodeToString(mac.Sum(nil))
}

// CheckCSRFToken reports whether token matches the cookie secret, in constant time.
func CheckCSRFToken(serverKey, secret, token string) bool {
	if secret == "" || token == "" {
		return false
	}
	return hmac.Equal([]byte(CSRFToken(serverKey, secret)), []byte(token))
}
