// Package migrations embeds the forward-only SQL migrations applied by the
// nest binary.
package migrations

import "embed"

// FS contains every migration in this directory, named NNNN_description.sql.
//
//go:embed *.sql
var FS embed.FS
