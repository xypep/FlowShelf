// Package config loads and validates the server configuration.
//
// Values come from three layers, later ones win: built-in defaults, an optional
// TOML file, and environment variables prefixed with FLOWSHELF_.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// EnvPrefix is prepended to every configuration key when read from the environment.
const EnvPrefix = "FLOWSHELF_"

// DefaultConfigPath is used when no explicit config file is given. A missing
// file at this path is not an error.
const DefaultConfigPath = "/config/flowshelf.toml"

// AccessMode controls whether anonymous visitors may see public entries.
type AccessMode string

const (
	AccessPrivate AccessMode = "private"
	AccessPublic  AccessMode = "public"
)

// Registration controls how new accounts come into existence.
type Registration string

const (
	RegistrationInvite         Registration = "invite"
	RegistrationApproval       Registration = "approval"
	RegistrationInviteApproval Registration = "invite+approval"
	RegistrationClosed         Registration = "closed"
)

// InviteRequired reports whether signing up needs a valid invite link.
func (r Registration) InviteRequired() bool {
	return r == RegistrationInvite || r == RegistrationInviteApproval
}

// ApprovalRequired reports whether new accounts start as pending.
func (r Registration) ApprovalRequired() bool {
	return r == RegistrationApproval || r == RegistrationInviteApproval
}

// Open reports whether self-registration is possible at all.
func (r Registration) Open() bool { return r != RegistrationClosed }

const minSecretKeyLen = 32

// Config is the validated runtime configuration.
type Config struct {
	AccessMode     AccessMode
	Registration   Registration
	DataDir        string
	ListenAddr     string
	BaseURL        string
	UploadMaxBytes int64
	// SecretKey may be empty; the server then generates one and stores it in DataDir.
	SecretKey string
	// TrustProxy makes the server honour X-Forwarded-For / X-Forwarded-Proto.
	TrustProxy bool
	// SessionTTL is how long a login stays valid without activity.
	SessionTTL time.Duration
	// BackupInterval is the time between automatic backups; 0 disables them.
	BackupInterval time.Duration
	// BackupKeep is the number of automatic backups to retain.
	BackupKeep int
	// SyncEnabled is the instance-wide default for repository sync.
	SyncEnabled bool
	// YouTubeThumbnails lets the server fetch the preview picture of linked
	// YouTube videos once and keep a copy. Off: videos show without picture.
	YouTubeThumbnails bool
}

// Default returns the built-in defaults.
func Default() Config {
	return Config{
		AccessMode:     AccessPrivate,
		Registration:   RegistrationInviteApproval,
		DataDir:        "/data",
		ListenAddr:     ":8080",
		BaseURL:        "http://localhost:8080",
		UploadMaxBytes: 5 << 30, // 5 GiB
		SessionTTL:     30 * 24 * time.Hour,
		BackupInterval: 24 * time.Hour,
		BackupKeep:     7,
		SyncEnabled:    true,

		YouTubeThumbnails: true,
	}
}

// Secure reports whether the instance is served over HTTPS (cookies get the Secure flag).
func (c Config) Secure() bool { return strings.HasPrefix(c.BaseURL, "https://") }

// keys lists every supported setting in file/env order of appearance in docs.
var keys = []string{
	"access_mode", "registration", "data_dir", "listen_addr", "base_url",
	"upload_max_bytes", "secret_key", "trust_proxy", "session_ttl",
	"backup_interval", "backup_keep", "sync_enabled", "youtube_thumbnails",
}

// Load reads the configuration. path may be empty, in which case
// DefaultConfigPath is tried and silently skipped when absent. An explicitly
// given path must exist. getenv is usually os.Getenv.
func Load(path string, getenv func(string) string) (Config, error) {
	raw, err := readFile(path)
	if err != nil {
		return Config{}, err
	}
	for _, key := range keys {
		if v := getenv(EnvPrefix + strings.ToUpper(key)); v != "" {
			raw[key] = v
		}
	}
	cfg := Default()
	var problems []string
	for _, key := range keys {
		value, ok := raw[key]
		if !ok {
			continue
		}
		if err := cfg.set(key, value); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", key, err))
		}
	}
	problems = append(problems, cfg.validate()...)
	if len(problems) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return cfg, nil
}

// readFile parses the TOML file into a flat key → string map so file and
// environment values run through the same parsing and validation.
func readFile(path string) (map[string]string, error) {
	explicit := path != ""
	if !explicit {
		path = DefaultConfigPath
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("read config file %s: %w", path, err)
	}
	var decoded map[string]any
	if err := toml.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("parse config file %s: %w", path, err)
	}
	known := make(map[string]bool, len(keys))
	for _, k := range keys {
		known[k] = true
	}
	out := make(map[string]string, len(decoded))
	var unknown []string
	for k, v := range decoded {
		if !known[k] {
			unknown = append(unknown, k)
			continue
		}
		out[k] = fmt.Sprint(v)
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("config file %s: unknown setting(s): %s", path, strings.Join(unknown, ", "))
	}
	return out, nil
}

func (c *Config) set(key, value string) error {
	value = strings.TrimSpace(value)
	var err error
	switch key {
	case "access_mode":
		c.AccessMode = AccessMode(strings.ToLower(value))
	case "registration":
		c.Registration = Registration(strings.ToLower(value))
	case "data_dir":
		c.DataDir = value
	case "listen_addr":
		c.ListenAddr = value
	case "base_url":
		c.BaseURL = strings.TrimRight(value, "/")
	case "upload_max_bytes":
		c.UploadMaxBytes, err = ParseBytes(value)
	case "secret_key":
		c.SecretKey = value
	case "trust_proxy":
		c.TrustProxy, err = parseBool(value)
	case "session_ttl":
		c.SessionTTL, err = parseDuration(value)
	case "backup_interval":
		c.BackupInterval, err = parseDuration(value)
	case "backup_keep":
		c.BackupKeep, err = strconv.Atoi(value)
		if err != nil {
			err = fmt.Errorf("%q is not a whole number", value)
		}
	case "sync_enabled":
		c.SyncEnabled, err = parseBool(value)
	case "youtube_thumbnails":
		c.YouTubeThumbnails, err = parseBool(value)
	}
	return err
}

func (c Config) validate() []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	switch c.AccessMode {
	case AccessPrivate, AccessPublic:
	default:
		add("access_mode: %q is not valid (use \"private\" or \"public\")", c.AccessMode)
	}
	switch c.Registration {
	case RegistrationInvite, RegistrationApproval, RegistrationInviteApproval, RegistrationClosed:
	default:
		add("registration: %q is not valid (use \"invite\", \"approval\", \"invite+approval\" or \"closed\")", c.Registration)
	}
	if c.DataDir == "" {
		add("data_dir: must not be empty")
	}
	if _, _, err := net.SplitHostPort(c.ListenAddr); err != nil {
		add("listen_addr: %q is not a host:port address (example \":8080\")", c.ListenAddr)
	}
	if u, err := url.Parse(c.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		add("base_url: %q must be an absolute http(s) URL (example \"https://shelf.example.org\")", c.BaseURL)
	}
	if c.UploadMaxBytes <= 0 {
		add("upload_max_bytes: must be greater than 0")
	}
	if c.SecretKey != "" && len(c.SecretKey) < minSecretKeyLen {
		add("secret_key: must be at least %d characters (or leave it empty to have one generated in data_dir)", minSecretKeyLen)
	}
	if c.SessionTTL < time.Minute {
		add("session_ttl: must be at least 1m")
	}
	if c.BackupInterval < 0 {
		add("backup_interval: must not be negative (0 disables backups)")
	}
	if c.BackupKeep < 1 {
		add("backup_keep: must be at least 1")
	}
	return problems
}

// ParseBytes parses a byte size such as "5368709120", "500MB" or "5 GiB".
// Decimal suffixes (KB, MB, GB, TB) and binary ones (KiB, MiB, GiB, TiB) are
// both read as powers of 1024, which is what people mean for upload limits.
func ParseBytes(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	number, unit := s[:i], strings.ToUpper(strings.TrimSpace(s[i:]))
	if number == "" {
		return 0, fmt.Errorf("%q is not a size (examples: 5368709120, 500MB, 5GB)", s)
	}
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size (examples: 5368709120, 500MB, 5GB)", s)
	}
	shift, ok := map[string]uint{
		"": 0, "B": 0,
		"K": 10, "KB": 10, "KIB": 10,
		"M": 20, "MB": 20, "MIB": 20,
		"G": 30, "GB": 30, "GIB": 30,
		"T": 40, "TB": 40, "TIB": 40,
	}[unit]
	if !ok {
		return 0, fmt.Errorf("%q has an unknown unit %q (use KB, MB, GB or TB)", s, unit)
	}
	return int64(value * float64(int64(1)<<shift)), nil
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("%q is not a boolean (use true or false)", s)
}

// parseDuration accepts Go durations ("12h", "30m") plus a day suffix ("30d").
func parseDuration(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not a duration (examples: 30m, 12h, 30d)", s)
		}
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration (examples: 30m, 12h, 30d)", s)
	}
	return d, nil
}
