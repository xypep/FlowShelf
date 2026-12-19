package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const secretFileName = "secret.key"

// EnsureSecretKey returns the configured secret key. When none is configured,
// it loads the key stored in DataDir, generating and persisting a new one on
// first start. The key never appears in logs.
func (c *Config) EnsureSecretKey() error {
	if c.SecretKey != "" {
		return nil
	}
	path := filepath.Join(c.DataDir, secretFileName)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		key := strings.TrimSpace(string(data))
		if len(key) < minSecretKeyLen {
			return fmt.Errorf("secret key file %s is too short; delete it to generate a new one", path)
		}
		c.SecretKey = key
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("read secret key file: %w", err)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("generate secret key: %w", err)
	}
	key := hex.EncodeToString(buf)
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		return fmt.Errorf("write secret key file: %w", err)
	}
	c.SecretKey = key
	return nil
}
