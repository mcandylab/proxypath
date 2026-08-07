package handlers

import (
	"log/slog"
	"net/http"
	"strings"

	"proxypath/internal/auth"
	"proxypath/internal/session"
)

// loginPath — адрес страницы входа.
const loginPath = "/admin/login"

// LoginForm показывает форму входа. Уже авторизованных отправляет в админку.
func (h *AdminHandler) LoginForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := session.FromContext(r.Context()); ok {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}

	data := loginData{baseData: h.newBase(r, "Вход")}
	data.Next = safeNext(r.URL.Query().Get("next"))
	render(w, r, h.tpl, h.logger, http.StatusOK, "login.html", data)
}

// Login обрабатывает отправку формы входа.
func (h *AdminHandler) Login(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(r); err != nil {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}

	login := strings.TrimSpace(r.PostFormValue("login"))
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))
	ip := auth.ClientIP(r)

	respondWithError := func(status int, message string) {
		data := loginData{baseData: h.newBase(r, "Вход")}
		data.Login = login
		data.Next = next
		data.Error = message
		render(w, r, h.tpl, h.logger, status, "login.html", data)
	}

	// Защита от перебора пароля.
	if !h.limiter.Allowed(ip) {
		h.logger.WarnContext(r.Context(), "login rate limited", slog.String("ip", ip))
		respondWithError(http.StatusTooManyRequests,
			"Слишком много неудачных попыток входа. Попробуйте позже.")
		return
	}

	if !h.authenticator.Verify(login, password) {
		h.limiter.Fail(ip)
		h.logger.WarnContext(r.Context(), "failed login attempt",
			slog.String("ip", ip), slog.String("login", login))
		respondWithError(http.StatusUnauthorized, "Неверный логин или пароль")
		return
	}

	h.limiter.Reset(ip)
	h.sessions.Issue(w, r, login)
	h.logger.InfoContext(r.Context(), "admin logged in", slog.String("ip", ip))

	if next == "" {
		next = "/admin"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// Logout завершает сессию.
func (h *AdminHandler) Logout(w http.ResponseWriter, r *http.Request) {
	h.sessions.Destroy(w, r)
	http.Redirect(w, r, loginPath, http.StatusSeeOther)
}

// safeNext допускает только относительные адреса внутри админки —
// это исключает open redirect после логина.
func safeNext(next string) string {
	if next == "" {
		return ""
	}
	if !strings.HasPrefix(next, "/admin") || strings.HasPrefix(next, "//") {
		return ""
	}
	if strings.ContainsAny(next, "\r\n") {
		return ""
	}
	return next
}

// parseForm разбирает форму. Размер тела уже ограничен middleware
// middleware.MaxBodyBytes, применённой ко всем админским маршрутам.
func parseForm(r *http.Request) error {
	return r.ParseForm()
}
