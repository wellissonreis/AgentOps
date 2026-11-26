// Package migrations embeds the versioned SQL schema. Files are named
// NNNN_description.sql and are immutable once released.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
