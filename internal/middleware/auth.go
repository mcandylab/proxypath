package middleware

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"proxypath/internal/session"
)

// Session загружает сессию из cookie в контекст запроса и гарантирует
// наличие CSRF-токена. Сама по себе доступ не ограничивает.
func Session(mgr *session.Manager) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			if s, err := mgr.Load(r); err == nil {
				ctx = session.WithSession(ctx, s)
			}
			ctx = session.WithCSRFToken(ctx, mgr.EnsureCSRFToken(w, r))

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireAuth пропускает дальше только аутентифицированных пользователей.
// Неавторизованных отправляет на страницу входа, запоминая исходный адрес.
func RequireAuth(loginPath string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := session.FromContext(r.Context()); ok {
				next.ServeHTTP(w, r)
				return
			}

			// Возвращаться после логина есть смысл только на GET-страницы.
			target := loginPath
			if r.Method == http.MethodGet && isSafeRedirect(r.URL.RequestURI()) {
				target = loginPath + "?next=" + url.QueryEscape(r.URL.RequestURI())
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
		})
	}
}

// CSRF проверяет токен у всех небезопасных методов.
func CSRF(mgr *session.Manager, logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}

			if !mgr.VerifyCSRF(r) {
				loggerFor(r.Context(), logger).Warn("csrf token mismatch",
					slog.String("path", r.URL.Path))
				http.Error(w, "403 Forbidden: недействительный CSRF-токен. Обновите страницу и попробуйте снова.",
					http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders выставляет защитные заголовки. Применяется только к
// админке: ответы прокси должны доходить до клиента без изменений.
func SecurityHeaders() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "same-origin")
			// Весь CSS/JS отдаётся с того же origin, внешние ресурсы не нужны.
			h.Set("Content-Security-Policy",
				"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
			if session.IsHTTPS(r) {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// NoStore запрещает кэширование страниц админки.
func NoStore() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store, max-age=0")
			next.ServeHTTP(w, r)
		})
	}
}

// MaxBodyBytes ограничивает размер тела запроса. Применяется только к
// админке — проксируемый трафик (загрузки файлов, multipart) не ограничен.
func MaxBodyBytes(limit int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// isSafeRedirect допускает только относительные пути внутри приложения,
// исключая open redirect (в т.ч. protocol-relative "//evil.com").
func isSafeRedirect(target string) bool {
	return strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "//")
}
