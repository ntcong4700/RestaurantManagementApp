// Package migrations embeds the reviewed SQL shipped with this binary.
package migrations

import "embed"

// Files contains only versioned SQL migrations; no external file paths are used.
//
//go:embed *.sql
var Files embed.FS

// Versions is the ordered history expected by the HTTP server. Keep it aligned
// with the embedded files; an integration test also checks schema readiness.
func Versions() []int64 { return []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14} }
