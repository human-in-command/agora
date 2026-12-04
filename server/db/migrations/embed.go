// Package migrations embeds the PostgreSQL SQL migration files so that
// compiled agora-server binaries can apply schema migrations without
// depending on source tree paths at runtime.
package migrations

import "embed"

// FS contains all embedded *.sql migration files in this directory.
//
//go:embed *.sql
var FS embed.FS
