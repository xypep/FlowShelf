package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flowshelf.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	path := writeFile(t, "")
	cfg, err := Load(path, env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AccessMode != AccessPrivate {
		t.Errorf("AccessMode = %q, want private", cfg.AccessMode)
	}
	if cfg.Registration != RegistrationInviteApproval {
		t.Errorf("Registration = %q, want invite+approval", cfg.Registration)
	}
	if cfg.DataDir != "/data" || cfg.ListenAddr != ":8080" {
		t.Errorf("DataDir/ListenAddr = %q/%q", cfg.DataDir, cfg.ListenAddr)
	}
	if cfg.UploadMaxBytes != 5<<30 {
		t.Errorf("UploadMaxBytes = %d, want 5 GiB", cfg.UploadMaxBytes)
	}
	if cfg.SecretKey != "" {
		t.Errorf("SecretKey should default to empty")
	}
	if cfg.SessionTTL != 30*24*time.Hour || cfg.BackupKeep != 7 || !cfg.SyncEnabled {
		t.Errorf("unexpected operational defaults: %+v", cfg)
	}
	if !cfg.YouTubeThumbnails {
		t.Error("YouTubeThumbnails should default to on")
	}
	if cfg.MemoryLimit != 80<<20 {
		t.Errorf("MemoryLimit = %d, want 80 MiB", cfg.MemoryLimit)
	}
}

func TestLoadMissingDefaultFileIsFine(t *testing.T) {
	// The default path does not exist in the test environment.
	if _, err := Load("", env(nil)); err != nil {
		t.Fatalf("Load without file: %v", err)
	}
}

func TestLoadMissingExplicitFileFails(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.toml"), env(nil))
	if err == nil || !strings.Contains(err.Error(), "read config file") {
		t.Fatalf("err = %v, want read error", err)
	}
}

func TestLoadFile(t *testing.T) {
	path := writeFile(t, `
access_mode = "public"
registration = "closed"
data_dir = "/srv/shelf"
listen_addr = "127.0.0.1:9000"
base_url = "https://shelf.example.org/"
upload_max_bytes = "2GB"
secret_key = "0123456789abcdef0123456789abcdef"
trust_proxy = true
session_ttl = "7d"
backup_interval = "12h"
backup_keep = 3
sync_enabled = false
youtube_thumbnails = false
memory_limit = "120MB"
`)
	cfg, err := Load(path, env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		AccessMode: AccessPublic, Registration: RegistrationClosed, DataDir: "/srv/shelf",
		ListenAddr: "127.0.0.1:9000", BaseURL: "https://shelf.example.org",
		UploadMaxBytes: 2 << 30, SecretKey: "0123456789abcdef0123456789abcdef",
		TrustProxy: true, SessionTTL: 7 * 24 * time.Hour, BackupInterval: 12 * time.Hour,
		BackupKeep: 3, SyncEnabled: false, MemoryLimit: 120 << 20,
	}
	if cfg != want {
		t.Errorf("cfg = %+v\nwant  %+v", cfg, want)
	}
	if !cfg.Secure() {
		t.Error("Secure() should be true for https base_url")
	}
}

func TestEnvOverridesFile(t *testing.T) {
	path := writeFile(t, `
access_mode = "private"
upload_max_bytes = 1024
listen_addr = ":8080"
`)
	cfg, err := Load(path, env(map[string]string{
		"FLOWSHELF_ACCESS_MODE":      "PUBLIC",
		"FLOWSHELF_UPLOAD_MAX_BYTES": "10MB",
		"FLOWSHELF_REGISTRATION":     "invite",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AccessMode != AccessPublic {
		t.Errorf("AccessMode = %q, env should win", cfg.AccessMode)
	}
	if cfg.UploadMaxBytes != 10<<20 {
		t.Errorf("UploadMaxBytes = %d, want 10 MiB", cfg.UploadMaxBytes)
	}
	if cfg.Registration != RegistrationInvite {
		t.Errorf("Registration = %q, want invite", cfg.Registration)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, file value should stay", cfg.ListenAddr)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"access mode", map[string]string{"FLOWSHELF_ACCESS_MODE": "open"}, `access_mode: "open" is not valid`},
		{"registration", map[string]string{"FLOWSHELF_REGISTRATION": "anyone"}, `registration: "anyone" is not valid`},
		{"listen addr", map[string]string{"FLOWSHELF_LISTEN_ADDR": "8080"}, "listen_addr"},
		{"base url", map[string]string{"FLOWSHELF_BASE_URL": "shelf.example.org"}, "base_url"},
		{"upload size text", map[string]string{"FLOWSHELF_UPLOAD_MAX_BYTES": "lots"}, "upload_max_bytes"},
		{"upload size unit", map[string]string{"FLOWSHELF_UPLOAD_MAX_BYTES": "5XB"}, "unknown unit"},
		{"upload size zero", map[string]string{"FLOWSHELF_UPLOAD_MAX_BYTES": "0"}, "greater than 0"},
		{"short secret", map[string]string{"FLOWSHELF_SECRET_KEY": "short"}, "secret_key: must be at least 32"},
		{"bool", map[string]string{"FLOWSHELF_TRUST_PROXY": "maybe"}, "trust_proxy"},
		{"duration", map[string]string{"FLOWSHELF_SESSION_TTL": "soon"}, "session_ttl"},
		{"ttl too small", map[string]string{"FLOWSHELF_SESSION_TTL": "1s"}, "at least 1m"},
		{"backup keep", map[string]string{"FLOWSHELF_BACKUP_KEEP": "0"}, "backup_keep"},
		{"backup keep text", map[string]string{"FLOWSHELF_BACKUP_KEEP": "many"}, "backup_keep"},
		{"memory limit text", map[string]string{"FLOWSHELF_MEMORY_LIMIT": "plenty"}, "memory_limit"},
		{"memory limit too low", map[string]string{"FLOWSHELF_MEMORY_LIMIT": "8MB"}, "memory_limit: must be at least 16MB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeFile(t, ""), env(tc.env))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestAllProblemsReportedAtOnce(t *testing.T) {
	_, err := Load(writeFile(t, ""), env(map[string]string{
		"FLOWSHELF_ACCESS_MODE":  "x",
		"FLOWSHELF_REGISTRATION": "y",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"access_mode", "registration"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestUnknownFileKeyFails(t *testing.T) {
	_, err := Load(writeFile(t, `acess_mode = "public"`), env(nil))
	if err == nil || !strings.Contains(err.Error(), "unknown setting(s): acess_mode") {
		t.Fatalf("err = %v, want unknown setting error", err)
	}
}

func TestBrokenTOMLFails(t *testing.T) {
	_, err := Load(writeFile(t, `access_mode = `), env(nil))
	if err == nil || !strings.Contains(err.Error(), "parse config file") {
		t.Fatalf("err = %v, want parse error", err)
	}
}

func TestParseBytes(t *testing.T) {
	cases := map[string]int64{
		"1024": 1024, "1KB": 1024, "1.5 MB": 3 << 19, "5GiB": 5 << 30, "2g": 2 << 30, "1TB": 1 << 40, "10 B": 10,
	}
	for in, want := range cases {
		got, err := ParseBytes(in)
		if err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestRegistrationHelpers(t *testing.T) {
	cases := []struct {
		reg                    Registration
		invite, approval, open bool
	}{
		{RegistrationInvite, true, false, true},
		{RegistrationApproval, false, true, true},
		{RegistrationInviteApproval, true, true, true},
		{RegistrationClosed, false, false, false},
	}
	for _, tc := range cases {
		if tc.reg.InviteRequired() != tc.invite || tc.reg.ApprovalRequired() != tc.approval || tc.reg.Open() != tc.open {
			t.Errorf("%s: helpers disagree with expectation", tc.reg)
		}
	}
}

func TestEnsureSecretKey(t *testing.T) {
	dir := t.TempDir()
	cfg := Default()
	cfg.DataDir = dir
	if err := cfg.EnsureSecretKey(); err != nil {
		t.Fatalf("EnsureSecretKey: %v", err)
	}
	if len(cfg.SecretKey) < minSecretKeyLen {
		t.Fatalf("generated key too short: %d", len(cfg.SecretKey))
	}
	info, err := os.Stat(filepath.Join(dir, secretFileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("secret file mode = %v, want 0600", info.Mode().Perm())
	}

	// A second start reuses the stored key.
	again := Default()
	again.DataDir = dir
	if err := again.EnsureSecretKey(); err != nil {
		t.Fatal(err)
	}
	if again.SecretKey != cfg.SecretKey {
		t.Error("stored key was not reused")
	}

	// A configured key is never replaced.
	fixed := Default()
	fixed.DataDir = dir
	fixed.SecretKey = strings.Repeat("k", 40)
	if err := fixed.EnsureSecretKey(); err != nil {
		t.Fatal(err)
	}
	if fixed.SecretKey != strings.Repeat("k", 40) {
		t.Error("configured key was replaced")
	}
}

func TestYouTubeThumbnailsSwitch(t *testing.T) {
	cfg, err := Load("", env(map[string]string{"FLOWSHELF_YOUTUBE_THUMBNAILS": "false"}))
	if err != nil || cfg.YouTubeThumbnails {
		t.Errorf("env false: %v, %v", cfg.YouTubeThumbnails, err)
	}
	path := writeFile(t, "youtube_thumbnails = false\n")
	cfg, err = Load(path, env(map[string]string{"FLOWSHELF_YOUTUBE_THUMBNAILS": "true"}))
	if err != nil || !cfg.YouTubeThumbnails {
		t.Errorf("env wins over file: %v, %v", cfg.YouTubeThumbnails, err)
	}
	if _, err := Load("", env(map[string]string{"FLOWSHELF_YOUTUBE_THUMBNAILS": "maybe"})); err == nil {
		t.Error("a value that is neither true nor false was accepted")
	}
}

func TestMemoryLimitSetting(t *testing.T) {
	cases := []struct {
		env  string
		want int64
	}{
		{"", 80 << 20},
		{"200MB", 200 << 20},
		{"1 GiB", 1 << 30},
		{"16MB", 16 << 20},
		{"0", 0},
		{"off", 0},
		{"OFF", 0},
	}
	for _, tc := range cases {
		cfg, err := Load("", env(map[string]string{"FLOWSHELF_MEMORY_LIMIT": tc.env}))
		if err != nil {
			t.Errorf("%q: %v", tc.env, err)
			continue
		}
		if cfg.MemoryLimit != tc.want {
			t.Errorf("%q: MemoryLimit = %d, want %d", tc.env, cfg.MemoryLimit, tc.want)
		}
	}
	path := writeFile(t, "memory_limit = \"off\"\n")
	cfg, err := Load(path, env(map[string]string{"FLOWSHELF_MEMORY_LIMIT": "64MB"}))
	if err != nil || cfg.MemoryLimit != 64<<20 {
		t.Errorf("env wins over file: %d, %v", cfg.MemoryLimit, err)
	}
}
