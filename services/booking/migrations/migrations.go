// Package migrations contains the service's ordered PostgreSQL schema changes.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
