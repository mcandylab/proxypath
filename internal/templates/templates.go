// Package templates отвечает за парсинг и рендеринг HTML-шаблонов.
package templates

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"time"
)

// Renderer хранит скомпилированные шаблоны страниц.
//
// Каждая страница компилируется вместе с общим layout'ом: так ошибки
// в шаблонах обнаруживаются на старте приложения, а не в рантайме.
type Renderer struct {
	pages map[string]*template.Template
}

var funcs = template.FuncMap{
	// formatTime приводит время к локальному читаемому виду.
	"formatTime": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		return t.Local().Format("02.01.2006 15:04")
	},
}

// New компилирует все страницы из fsys (ожидается layout.html и pages/*.html).
func New(fsys fs.FS) (*Renderer, error) {
	pageFiles, err := fs.Glob(fsys, "pages/*.html")
	if err != nil {
		return nil, fmt.Errorf("glob pages: %w", err)
	}
	if len(pageFiles) == 0 {
		return nil, fmt.Errorf("no page templates found")
	}

	r := &Renderer{pages: make(map[string]*template.Template, len(pageFiles))}
	for _, page := range pageFiles {
		name := path.Base(page)
		tmpl, err := template.New("layout.html").Funcs(funcs).ParseFS(fsys, "layout.html", page)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		r.pages[name] = tmpl
	}
	return r, nil
}

// Render отрисовывает страницу и отдаёт её клиенту с указанным статусом.
//
// Шаблон рендерится в буфер: если он упадёт на середине, клиент не получит
// «полуготовую» страницу с уже отправленным статусом 200.
func (r *Renderer) Render(w http.ResponseWriter, status int, page string, data any) error {
	tmpl, ok := r.pages[page]
	if !ok {
		return fmt.Errorf("template %q not found", page)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("execute template %s: %w", page, err)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}
