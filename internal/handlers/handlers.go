// Package handlers содержит HTTP-обработчики админки, healthcheck
// и сборку маршрутизатора приложения.
package handlers

import (
	"log/slog"
	"net/http"
	"strings"

	"proxypath/internal/domain"
	"proxypath/internal/middleware"
	"proxypath/internal/session"
	"proxypath/internal/templates"
)

// flash — одноразовое уведомление под шапкой страницы.
type flash struct {
	Kind string // success | error
	Text string
}

// baseData — общие поля, доступные во всех шаблонах через layout.
type baseData struct {
	Title         string
	Username      string
	Authenticated bool
	CSRFToken     string
	Flash         *flash
	BaseURL       string
}

// dashboardData — данные страницы со списком маршрутов.
type dashboardData struct {
	baseData
	Routes       []domain.Route
	Total        int
	EnabledCount int
}

// routeForm — значения формы маршрута (переиспользуются при ошибке валидации).
type routeForm struct {
	ID        int64
	Path      string
	TargetURL string
	Enabled   bool
}

// routeFormData — данные страницы создания/редактирования маршрута.
type routeFormData struct {
	baseData
	Form       routeForm
	Errors     map[string]string
	IsEdit     bool
	FormAction string
}

// loginData — данные страницы входа.
type loginData struct {
	baseData
	Login string
	Next  string
	Error string
}

// errorData — данные страницы ошибки.
type errorData struct {
	baseData
	Code    int
	Heading string
	Message string
}

// newBase собирает общие для всех страниц данные из контекста запроса.
func (h *AdminHandler) newBase(r *http.Request, title string) baseData {
	b := baseData{
		Title:     title,
		CSRFToken: session.CSRFTokenFrom(r.Context()),
		BaseURL:   BaseURL(r),
	}
	if s, ok := session.FromContext(r.Context()); ok {
		b.Authenticated = true
		b.Username = s.Username
	}
	return b
}

// BaseURL восстанавливает внешний адрес приложения из запроса.
// Домен нигде не зашит: за nginx/traefik работают заголовки
// X-Forwarded-Proto и X-Forwarded-Host.
func BaseURL(r *http.Request) string {
	scheme := "http"
	if session.IsHTTPS(r) {
		scheme = "https"
	}

	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		// Заголовок может содержать список хостов — берём первый.
		first, _, _ := strings.Cut(forwarded, ",")
		if first = strings.TrimSpace(first); first != "" {
			host = first
		}
	}
	return scheme + "://" + host
}

// render отрисовывает страницу, а при сбое шаблона отдаёт 500.
func render(w http.ResponseWriter, r *http.Request, tpl *templates.Renderer, logger *slog.Logger, status int, page string, data any) {
	if err := tpl.Render(w, status, page, data); err != nil {
		logger.ErrorContext(r.Context(), "render template failed",
			slog.String("page", page),
			slog.String("request_id", middleware.RequestIDFrom(r.Context())),
			slog.String("error", err.Error()),
		)
	}
}
