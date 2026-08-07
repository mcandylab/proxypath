package proxy

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync/atomic"

	"proxypath/internal/domain"
)

// Registry — потокобезопасный реестр активных маршрутов и одновременно
// http.Handler, обслуживающий проксируемый трафик.
//
// Снапшот маршрутов хранится в atomic.Pointer: чтение на горячем пути
// происходит без блокировок, а обновление (из админки) атомарно
// подменяет весь срез целиком.
type Registry struct {
	transport http.RoundTripper
	logger    *slog.Logger
	opts      Options
	entries   atomic.Pointer[[]*entry]
}

// NewRegistry создаёт пустой реестр.
func NewRegistry(transport http.RoundTripper, logger *slog.Logger, opts Options) *Registry {
	r := &Registry{transport: transport, logger: logger, opts: opts}
	empty := make([]*entry, 0)
	r.entries.Store(&empty)
	return r
}

// Apply перестраивает снапшот маршрутов. Вызывается при старте и после
// любого изменения маршрутов в админке — перезапуск приложения не нужен.
//
// Некорректный маршрут (например, испорченный target_url) не роняет
// применение: он логируется и пропускается.
func (r *Registry) Apply(routes []domain.Route) {
	compiled := make([]*entry, 0, len(routes))
	for _, route := range routes {
		e, err := newEntry(route.ID, route.Path, route.TargetURL, r.transport, r.logger, r.opts)
		if err != nil {
			r.logger.Error("skip invalid route",
				slog.Int64("id", route.ID),
				slog.String("path", route.Path),
				slog.String("target", route.TargetURL),
				slog.String("error", err.Error()),
			)
			continue
		}
		compiled = append(compiled, e)
	}

	// Сортировка по убыванию длины префикса даёт longest-prefix match:
	// при маршрутах /api и /api/v2 запрос /api/v2/x попадёт в /api/v2.
	sort.SliceStable(compiled, func(i, j int) bool {
		return len(compiled[i].prefix) > len(compiled[j].prefix)
	})

	r.entries.Store(&compiled)
	r.logger.Info("proxy routes reloaded", slog.Int("count", len(compiled)))
}

// Len возвращает количество активных маршрутов.
func (r *Registry) Len() int {
	return len(*r.entries.Load())
}

// lookup ищет маршрут, обслуживающий указанный путь.
func (r *Registry) lookup(path string) *entry {
	for _, e := range *r.entries.Load() {
		if e.matches(path) {
			return e
		}
	}
	return nil
}

// ServeHTTP проксирует запрос в соответствующий upstream.
// Если подходящего маршрута нет — 404.
func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	e := r.lookup(req.URL.Path)
	if e == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "404 no proxy route matches this path\n")
		return
	}

	// Кладём информацию о маршруте в контекст, чтобы logging middleware
	// могла показать, куда именно ушёл запрос.
	req = req.WithContext(withRouteInfo(req.Context(), RouteInfo{
		ID:       e.id,
		Path:     e.prefix,
		Upstream: e.target.String(),
	}))

	e.rp.ServeHTTP(w, req)
}

// RouteInfo — сведения о сработавшем маршруте для логирования.
type RouteInfo struct {
	ID       int64
	Path     string
	Upstream string
}

type routeInfoKey struct{}

func withRouteInfo(ctx context.Context, info RouteInfo) context.Context {
	return context.WithValue(ctx, routeInfoKey{}, info)
}

// RouteInfoFrom извлекает информацию о маршруте из контекста запроса.
func RouteInfoFrom(ctx context.Context) (RouteInfo, bool) {
	info, ok := ctx.Value(routeInfoKey{}).(RouteInfo)
	return info, ok
}
