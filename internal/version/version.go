// Package version exposes build metadata injected at link time.
package version

// Version is set via -ldflags "-X github.com/xypep/flowshelf/internal/version.Version=...".
var Version = "dev"
