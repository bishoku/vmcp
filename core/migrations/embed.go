// Package migrations retains the v2 SQL history for regression tests.
// Production v3 binaries import only the independent migrations/v3 package.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
