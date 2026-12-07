// Package migrations holds the SQL migrations, embedded so the binary can run them.
package migrations

import "embed"

// FS contains every migration file, applied in order by goose.
//
//go:embed *.sql
var FS embed.FS
