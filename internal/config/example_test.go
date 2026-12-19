package config

import (
	"path/filepath"
	"testing"
)

// The shipped example file must stay loadable and equal to the defaults.
func TestExampleConfigMatchesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "deploy", "flowshelf.example.toml"), env(nil))
	if err != nil {
		t.Fatalf("example config does not load: %v", err)
	}
	if cfg != Default() {
		t.Errorf("example config differs from defaults:\n got %+v\nwant %+v", cfg, Default())
	}
}
