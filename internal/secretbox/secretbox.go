// Package secretbox encrypts small secrets (access tokens) for storage in
// the database. The key is derived from the instance's secret key, so a
// copy of the database alone does not give the secrets away.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// ErrUnreadable means a sealed value cannot be opened: it was sealed with
// another secret key, for another context, or it is damaged.
var ErrUnreadable = errors.New("secretbox: cannot open the sealed value")

// version starts every sealed value, so the format can change later.
const version = 1

// Box seals and opens values for one purpose.
type Box struct {
	aead cipher.AEAD
}

// New derives the key for a purpose ("sync-token") from the secret key of
// the instance. Boxes for different purposes cannot open each other's
// values.
func New(secret []byte, purpose string) (*Box, error) {
	if len(secret) == 0 {
		return nil, errors.New("secretbox: no secret key")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "flowshelf/"+purpose+"/v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("set up cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("set up cipher: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plain. The context names where the value belongs
// ("entry:42"); a sealed value only opens with the same context, so it
// cannot be moved to another row.
func (b *Box) Seal(plain []byte, context string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("make nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plain)+b.aead.Overhead())
	out = append(out, version)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plain, []byte(context)), nil
}

// Open decrypts a value made by Seal with the same context.
func (b *Box) Open(sealed []byte, context string) ([]byte, error) {
	size := b.aead.NonceSize()
	if len(sealed) < 1+size+b.aead.Overhead() || sealed[0] != version {
		return nil, ErrUnreadable
	}
	plain, err := b.aead.Open(nil, sealed[1:1+size], sealed[1+size:], []byte(context))
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}
