package middleware

import (
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"proxypath/internal/auth"
	"proxypath/internal/proxy"
)

// RequestID присваивает каждому запросу короткий идентификатор и
// возвращает его клиенту в заголовке X-Request-ID.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := newRequestID()
			w.Header().Set("X-Request-ID", id)
			next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
		})
	}
}

// Logger пишет структурированный лог по каждому запросу: время, метод,
// путь, статус, длительность. Тела запросов и ответов не логируются —
// через прокси могут идти платёжные и персональные данные.
func Logger(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			duration := time.Since(start)
			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Duration("duration", duration.Round(time.Microsecond)),
				slog.Int64("bytes", rec.bytes),
				slog.String("ip", auth.ClientIP(r)),
			}
			if id := RequestIDFrom(r.Context()); id != "" {
				attrs = append(attrs, slog.String("request_id", id))
			}
			// Для проксированных запросов дополнительно показываем,
			// какое правило сработало и куда ушёл запрос.
			if info, ok := proxy.RouteInfoFrom(r.Context()); ok {
				attrs = append(attrs,
					slog.String("route", info.Path),
					slog.String("upstream", info.Upstream),
				)
			}

			level := slog.LevelInfo
			switch {
			case rec.status >= 500:
				level = slog.LevelError
			case rec.status >= 400:
				level = slog.LevelWarn
			}
			logger.LogAttrs(r.Context(), level, "http request", attrs...)
		})
	}
}

// Recover перехватывает панику в любом обработчике: клиент получает 500,
// а процесс остаётся жив.
func Recover(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Собственная обёртка нужна, чтобы понимать, были ли уже
			// отправлены заголовки, — тогда отдавать 500 поздно.
			rw := &responseRecorder{ResponseWriter: w, status: http.StatusOK}

			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				// http.ErrAbortHandler — штатный способ прервать ответ,
				// его использует в том числе httputil.ReverseProxy.
				if rec == http.ErrAbortHandler {
					panic(rec)
				}

				loggerFor(r.Context(), logger).Error("panic recovered",
					slog.Any("panic", rec),
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.String("stack", string(debug.Stack())),
				)

				// Заголовки могли быть уже отправлены — тогда пишем только лог.
				if rw.wroteHeader {
					return
				}
				rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
				rw.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(rw, "500 Internal Server Error\n")
			}()

			next.ServeHTTP(rw, r)
		})
	}
}

func newRequestID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "unknown"
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}
