// Package web встраивает HTML-шаблоны и статику в бинарник, чтобы
// приложение деплоилось одним файлом без внешних зависимостей.
package web

import (
	"embed"
	"io/fs"
)

//go:embed templates/layout.html templates/pages/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

// Templates возвращает файловую систему шаблонов с корнем в templates/.
func Templates() fs.FS {
	sub, err := fs.Sub(templatesFS, "templates")
	if err != nil {
		panic(err) // невозможно: путь фиксирован во время компиляции
	}
	return sub
}

// Static возвращает файловую систему статики с корнем в static/.
func Static() fs.FS {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
