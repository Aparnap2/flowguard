// Package migrations embeds the versioned SQL migrations applied by goose.
package migrations

import "embed"

// FS holds the migration files shipped inside the binary.
//
//go:embed *.sql
var FS embed.FS
