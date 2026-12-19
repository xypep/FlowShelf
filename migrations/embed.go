// Package migrations embeds the versioned SQL schema files.
package migrations

import "embed"

// FS holds every migration file (NNNN_name.sql).
//
//go:embed *.sql
var FS embed.FS
