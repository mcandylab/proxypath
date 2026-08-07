// Package middleware содержит HTTP-обвязку: восстановление после паник,
// логирование, идентификаторы запросов, сессии, авторизацию и CSRF.
package middleware

import (
	"context"
	"log/slog"
	"net/http"
)

// Middleware — стандартная сигнатура обёртки над http.Handler.
type Middleware func(http.Handler) http.Handler

// Chain применяет middleware в порядке объявления: первый в списке
// окажется самым внешним.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// responseRecorder перехватывает статус и объём ответа для логирования,
// не мешая стримингу.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	// Информационные ответы 1xx (100 Continue, 103 Early Hints) предшествуют
	// финальному статусу и не завершают заголовки: httputil.ReverseProxy
	// пробрасывает их клиенту отдельным вызовом. Если считать такой ответ
	// финальным, реальный статус upstream'а будет потерян.
	if status >= 100 && status < 200 {
		r.ResponseWriter.WriteHeader(status)
		return
	}
	r.status = status
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap позволяет http.ResponseController добраться до исходного writer'а,
// а httputil.ReverseProxy — до Flusher и Hijacker (нужно для SSE и WebSocket).
func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

type requestIDKey struct{}

// WithRequestID кладёт идентификатор запроса в контекст.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDFrom возвращает идентификатор запроса из контекста.
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// loggerFor добавляет к логгеру идентификатор запроса, если он есть.
func loggerFor(ctx context.Context, logger *slog.Logger) *slog.Logger {
	if id := RequestIDFrom(ctx); id != "" {
		return logger.With(slog.String("request_id", id))
	}
	return logger
}
