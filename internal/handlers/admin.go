package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"proxypath/internal/auth"
	"proxypath/internal/service"
	"proxypath/internal/session"
	"proxypath/internal/templates"
)

// AdminHandler обслуживает страницы административной панели.
type AdminHandler struct {
	routes        *service.RouteService
	tpl           *templates.Renderer
	sessions      *session.Manager
	authenticator *auth.Authenticator
	limiter       *auth.RateLimiter
	logger        *slog.Logger
}

// NewAdminHandler собирает обработчик админки.
func NewAdminHandler(
	routes *service.RouteService,
	tpl *templates.Renderer,
	sessions *session.Manager,
	authenticator *auth.Authenticator,
	limiter *auth.RateLimiter,
	logger *slog.Logger,
) *AdminHandler {
	return &AdminHandler{
		routes:        routes,
		tpl:           tpl,
		sessions:      sessions,
		authenticator: authenticator,
		limiter:       limiter,
		logger:        logger,
	}
}

// Dashboard показывает таблицу всех маршрутов.
func (h *AdminHandler) Dashboard(w http.ResponseWriter, r *http.Request) {
	routes, err := h.routes.List(r.Context())
	if err != nil {
		h.serverError(w, r, "list routes", err)
		return
	}

	enabled := 0
	for _, route := range routes {
		if route.Enabled {
			enabled++
		}
	}

	data := dashboardData{
		baseData:     h.newBase(r, "Маршруты"),
		Routes:       routes,
		Total:        len(routes),
		EnabledCount: enabled,
	}
	data.Flash = flashFromQuery(r)
	render(w, r, h.tpl, h.logger, http.StatusOK, "dashboard.html", data)
}

// NewRouteForm показывает пустую форму создания маршрута.
func (h *AdminHandler) NewRouteForm(w http.ResponseWriter, r *http.Request) {
	data := routeFormData{
		baseData:   h.newBase(r, "Новый маршрут"),
		Form:       routeForm{Enabled: true},
		Errors:     map[string]string{},
		FormAction: "/admin/routes",
	}
	render(w, r, h.tpl, h.logger, http.StatusOK, "route_form.html", data)
}

// CreateRoute обрабатывает создание маршрута.
func (h *AdminHandler) CreateRoute(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(r); err != nil {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}

	form := routeForm{
		Path:      r.PostFormValue("path"),
		TargetURL: r.PostFormValue("target_url"),
		Enabled:   r.PostFormValue("enabled") != "",
	}

	route, err := h.routes.Create(r.Context(), service.RouteInput{
		Path:      form.Path,
		TargetURL: form.TargetURL,
		Enabled:   form.Enabled,
	})
	if err != nil {
		var verr *service.ValidationError
		if errors.As(err, &verr) {
			data := routeFormData{
				baseData:   h.newBase(r, "Новый маршрут"),
				Form:       form,
				Errors:     verr.Fields,
				FormAction: "/admin/routes",
			}
			render(w, r, h.tpl, h.logger, http.StatusUnprocessableEntity, "route_form.html", data)
			return
		}
		h.serverError(w, r, "create route", err)
		return
	}

	h.logger.InfoContext(r.Context(), "route created",
		slog.Int64("id", route.ID),
		slog.String("path", route.Path),
		slog.String("target", route.TargetURL),
	)
	http.Redirect(w, r, "/admin?msg=created", http.StatusSeeOther)
}

// EditRouteForm показывает форму редактирования маршрута.
func (h *AdminHandler) EditRouteForm(w http.ResponseWriter, r *http.Request) {
	id, ok := h.routeID(w, r)
	if !ok {
		return
	}

	route, err := h.routes.Get(r.Context(), id)
	if err != nil {
		h.routeLookupError(w, r, err)
		return
	}

	data := routeFormData{
		baseData: h.newBase(r, "Редактирование маршрута"),
		Form: routeForm{
			ID:        route.ID,
			Path:      route.Path,
			TargetURL: route.TargetURL,
			Enabled:   route.Enabled,
		},
		Errors:     map[string]string{},
		IsEdit:     true,
		FormAction: "/admin/routes/" + strconv.FormatInt(route.ID, 10),
	}
	render(w, r, h.tpl, h.logger, http.StatusOK, "route_form.html", data)
}

// UpdateRoute сохраняет изменения маршрута.
func (h *AdminHandler) UpdateRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := h.routeID(w, r)
	if !ok {
		return
	}
	if err := parseForm(r); err != nil {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}

	form := routeForm{
		ID:        id,
		Path:      r.PostFormValue("path"),
		TargetURL: r.PostFormValue("target_url"),
		Enabled:   r.PostFormValue("enabled") != "",
	}

	route, err := h.routes.Update(r.Context(), id, service.RouteInput{
		Path:      form.Path,
		TargetURL: form.TargetURL,
		Enabled:   form.Enabled,
	})
	if err != nil {
		var verr *service.ValidationError
		if errors.As(err, &verr) {
			data := routeFormData{
				baseData:   h.newBase(r, "Редактирование маршрута"),
				Form:       form,
				Errors:     verr.Fields,
				IsEdit:     true,
				FormAction: "/admin/routes/" + strconv.FormatInt(id, 10),
			}
			render(w, r, h.tpl, h.logger, http.StatusUnprocessableEntity, "route_form.html", data)
			return
		}
		if errors.Is(err, service.ErrNotFound) {
			h.routeLookupError(w, r, err)
			return
		}
		h.serverError(w, r, "update route", err)
		return
	}

	h.logger.InfoContext(r.Context(), "route updated",
		slog.Int64("id", route.ID),
		slog.String("path", route.Path),
		slog.String("target", route.TargetURL),
		slog.Bool("enabled", route.Enabled),
	)
	http.Redirect(w, r, "/admin?msg=updated", http.StatusSeeOther)
}

// ToggleRoute включает/выключает маршрут.
func (h *AdminHandler) ToggleRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := h.routeID(w, r)
	if !ok {
		return
	}

	route, err := h.routes.Toggle(r.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			h.routeLookupError(w, r, err)
			return
		}
		h.serverError(w, r, "toggle route", err)
		return
	}

	h.logger.InfoContext(r.Context(), "route toggled",
		slog.Int64("id", route.ID), slog.Bool("enabled", route.Enabled))

	msg := "disabled"
	if route.Enabled {
		msg = "enabled"
	}
	http.Redirect(w, r, "/admin?msg="+msg, http.StatusSeeOther)
}

// DeleteRoute удаляет маршрут.
func (h *AdminHandler) DeleteRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := h.routeID(w, r)
	if !ok {
		return
	}

	if err := h.routes.Delete(r.Context(), id); err != nil {
		if errors.Is(err, service.ErrNotFound) {
			h.routeLookupError(w, r, err)
			return
		}
		h.serverError(w, r, "delete route", err)
		return
	}

	h.logger.InfoContext(r.Context(), "route deleted", slog.Int64("id", id))
	http.Redirect(w, r, "/admin?msg=deleted", http.StatusSeeOther)
}

// NotFound отдаёт оформленную 404 внутри админки.
func (h *AdminHandler) NotFound(w http.ResponseWriter, r *http.Request) {
	h.renderError(w, r, http.StatusNotFound, "Страница не найдена",
		"Проверьте адрес — такой страницы в панели управления нет.")
}

// routeID извлекает и валидирует {id} из адреса.
func (h *AdminHandler) routeID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		h.renderError(w, r, http.StatusBadRequest, "Некорректный идентификатор",
			"Идентификатор маршрута должен быть положительным числом.")
		return 0, false
	}
	return id, true
}

func (h *AdminHandler) routeLookupError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, service.ErrNotFound) {
		h.renderError(w, r, http.StatusNotFound, "Маршрут не найден",
			"Возможно, он был удалён в другой вкладке.")
		return
	}
	h.serverError(w, r, "get route", err)
}

func (h *AdminHandler) serverError(w http.ResponseWriter, r *http.Request, op string, err error) {
	h.logger.ErrorContext(r.Context(), "admin handler failed",
		slog.String("op", op), slog.String("error", err.Error()))
	h.renderError(w, r, http.StatusInternalServerError, "Внутренняя ошибка",
		"Что-то пошло не так. Подробности записаны в лог приложения.")
}

func (h *AdminHandler) renderError(w http.ResponseWriter, r *http.Request, code int, heading, message string) {
	data := errorData{
		baseData: h.newBase(r, heading),
		Code:     code,
		Heading:  heading,
		Message:  message,
	}
	render(w, r, h.tpl, h.logger, code, "error.html", data)
}

// flashFromQuery превращает код в query-параметре в сообщение.
// Через URL передаётся только код — произвольный текст пользователя
// в интерфейс не попадает.
func flashFromQuery(r *http.Request) *flash {
	switch r.URL.Query().Get("msg") {
	case "created":
		return &flash{Kind: "success", Text: "Маршрут создан и уже обслуживает запросы."}
	case "updated":
		return &flash{Kind: "success", Text: "Маршрут обновлён."}
	case "deleted":
		return &flash{Kind: "success", Text: "Маршрут удалён."}
	case "enabled":
		return &flash{Kind: "success", Text: "Маршрут включён."}
	case "disabled":
		return &flash{Kind: "success", Text: "Маршрут выключен."}
	default:
		return nil
	}
}
