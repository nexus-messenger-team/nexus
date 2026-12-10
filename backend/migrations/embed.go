// Package migrations содержит SQL-миграции бэкенда.
package migrations

import "embed"

// Files встраивает SQL-миграции, чтобы команды работали из любой текущей директории.
//
//go:embed *.sql
var Files embed.FS
