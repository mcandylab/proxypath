// Package migrations встраивает SQL-миграции в бинарник, чтобы приложение
// можно было деплоить одним файлом.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
