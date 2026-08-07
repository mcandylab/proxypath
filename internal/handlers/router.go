package handlers

import (
	"io/fs"
	"log/slog"
	"net/http"

	"proxypath/internal/middleware"
	"proxypath/internal/session"
)

// maxAdminBodyBytes ограничивает размер тела админских форм.
const maxAdminBodyBytes = 64 << 10 // 64 KiB

// RouterDeps — зависимости маршрутизатора.
type RouterDeps struct {
	Admin    *AdminHandler
	Proxy    http.Handler
	Sessions *session.Manager
	Static   fs.FS
	Logger   *slog.Logger
}

// NewRouter собирает http.Handler всего приложения.
//
// Используется стандартный http.ServeMux (Go 1.22+): он поддерживает
// шаблоны с методами и параметрами, выбирает наиболее специфичный
// маршрут независимо от порядка регистрации и нормализует путь,
// что закрывает directory traversal вида /admin/../..
//
// Все запросы, не совпавшие с /health, /static/ и /admin/..., попадают
// в catch-all "/" и обслуживаются reverse proxy.
func NewRouter(deps RouterDeps) http.Handler {
	mux := http.NewServeMux()

	// Публичные endpoint'ы.
	mux.HandleFunc("GET /health", Health)
	mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler(deps.Static)))

	// Общая обвязка админки: ограничение тела, сессия, CSRF, заголовки
	// безопасности и запрет кэширования.
	public := func(h http.HandlerFunc) http.Handler {
		return middleware.Chain(h,
			middleware.MaxBodyBytes(maxAdminBodyBytes),
			middleware.NoStore(),
			middleware.SecurityHeaders(),
			middleware.Session(deps.Sessions),
			middleware.CSRF(deps.Sessions, deps.Logger),
		)
	}
	// Защищённые страницы дополнительно требуют активной сессии.
	protected := func(h http.HandlerFunc) http.Handler {
		return middleware.Chain(h,
			middleware.MaxBodyBytes(maxAdminBodyBytes),
			middleware.NoStore(),
			middleware.SecurityHeaders(),
			middleware.Session(deps.Sessions),
			middleware.RequireAuth(loginPath),
			middleware.CSRF(deps.Sessions, deps.Logger),
		)
	}

	// Аутентификация.
	mux.Handle("GET /admin/login", public(deps.Admin.LoginForm))
	mux.Handle("POST /admin/login", public(deps.Admin.Login))
	mux.Handle("POST /admin/logout", protected(deps.Admin.Logout))

	// Управление маршрутами.
	mux.Handle("GET /admin", protected(deps.Admin.Dashboard))
	mux.Handle("GET /admin/{$}", protected(deps.Admin.Dashboard)) // тот же адрес со слэшем
	mux.Handle("GET /admin/routes/new", protected(deps.Admin.NewRouteForm))
	mux.Handle("POST /admin/routes", protected(deps.Admin.CreateRoute))
	mux.Handle("GET /admin/routes/{id}/edit", protected(deps.Admin.EditRouteForm))
	mux.Handle("POST /admin/routes/{id}", protected(deps.Admin.UpdateRoute))
	mux.Handle("POST /admin/routes/{id}/toggle", protected(deps.Admin.ToggleRoute))
	mux.Handle("POST /admin/routes/{id}/delete", protected(deps.Admin.DeleteRoute))

	// Любой другой адрес внутри /admin/ — оформленная 404, а не прокси.
	mux.Handle("/admin/", protected(deps.Admin.NotFound))

	// Всё остальное уходит в reverse proxy.
	mux.Handle("/", deps.Proxy)

	return middleware.Chain(mux,
		middleware.RequestID(),
		middleware.Recover(deps.Logger),
		middleware.Logger(deps.Logger),
	)
}

// staticHandler отдаёт встроенную статику с кэшированием.
func staticHandler(fsys fs.FS) http.Handler {
	fileServer := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		fileServer.ServeHTTP(w, r)
	})
}
