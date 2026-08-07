// Package proxy реализует прозрачный reverse proxy поверх httputil.ReverseProxy.
//
// Активные маршруты держатся в памяти (см. Registry), поэтому на «горячем»
// пути проксирования нет ни одного обращения к БД, а изменения в админке
// применяются мгновенно, без перезапуска процесса.
package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// Options — настройки транспорта и поведения прокси.
type Options struct {
	XForwarded    bool // добавлять X-Forwarded-For/Host/Proto
	DialTimeout   time.Duration
	IdleConnTTL   time.Duration
	MaxIdleConns  int
	TLSSkipVerify bool
}

// NewTransport собирает http.Transport, общий для всех маршрутов:
// один пул keep-alive соединений на всё приложение.
func NewTransport(opts Options) *http.Transport {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 10 * time.Second
	}
	if opts.IdleConnTTL <= 0 {
		opts.IdleConnTTL = 90 * time.Second
	}
	if opts.MaxIdleConns <= 0 {
		opts.MaxIdleConns = 100
	}

	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   opts.DialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          opts.MaxIdleConns,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       opts.IdleConnTTL,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		// ResponseHeaderTimeout намеренно не выставляем: прокси должен
		// одинаково хорошо работать с долгими запросами, SSE и стримингом.
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: opts.TLSSkipVerify, //nolint:gosec // управляется явной настройкой PROXY_TLS_SKIP_VERIFY
		},
	}
}

// entry — скомпилированный маршрут: путь-префикс, целевой URL и готовый
// ReverseProxy с замыканием на этот маршрут.
type entry struct {
	id     int64
	prefix string
	target *url.URL
	rp     *httputil.ReverseProxy
}

// newEntry компилирует доменный маршрут в готовый к работе обработчик.
func newEntry(id int64, prefix, targetURL string, transport http.RoundTripper, logger *slog.Logger, opts Options) (*entry, error) {
	target, err := url.Parse(targetURL)
	if err != nil {
		return nil, fmt.Errorf("parse target url %q: %w", targetURL, err)
	}
	if target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("target url %q must contain scheme and host", targetURL)
	}
	// Завершающий слэш в target приводит к двойному "//" при склейке.
	target.Path = strings.TrimSuffix(target.Path, "/")

	e := &entry{id: id, prefix: prefix, target: target}

	e.rp = &httputil.ReverseProxy{
		// Rewrite (в отличие от устаревшего Director) сам очищает
		// входящие X-Forwarded-* заголовки, не давая клиенту их подделать.
		Rewrite: func(pr *httputil.ProxyRequest) {
			stripPrefix(pr.Out.URL, prefix)
			// SetURL подставляет scheme/host цели, аккуратно склеивает пути
			// (с сохранением percent-encoding) и объединяет query-параметры.
			// Host исходящего запроса при этом берётся из target — это то,
			// что ожидает практически любой внешний API (роутинг + SNI).
			pr.SetURL(target)
			if opts.XForwarded {
				pr.SetXForwarded()
			}
		},
		Transport: transport,
		// -1 — сбрасывать буфер немедленно после каждой записи: важно для
		// SSE, chunked-ответов и любого стриминга.
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
		ErrorHandler:  errorHandler(logger, prefix, target),
	}
	return e, nil
}

// errorHandler превращает ошибки обращения к upstream в корректные 5xx.
func errorHandler(logger *slog.Logger, prefix string, target *url.URL) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		// Клиент отвалился первым — писать ответ уже некому.
		if errors.Is(err, context.Canceled) || errors.Is(r.Context().Err(), context.Canceled) {
			logger.DebugContext(r.Context(), "client canceled proxied request",
				slog.String("route", prefix), slog.String("upstream", target.String()))
			return
		}

		status := http.StatusBadGateway
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			status = http.StatusGatewayTimeout
		}

		logger.ErrorContext(r.Context(), "upstream request failed",
			slog.String("route", prefix),
			slog.String("upstream", target.String()),
			slog.Int("status", status),
			slog.String("error", err.Error()),
		)

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, http.StatusText(status)+"\n")
	}
}

// stripPrefix убирает префикс маршрута из пути исходящего запроса,
// сохраняя исходное percent-кодирование (RawPath).
//
//	prefix=/payments, path=/payments/v3/charges -> /v3/charges
//	prefix=/payments, path=/payments            -> "" (склеится в "/")
func stripPrefix(u *url.URL, prefix string) {
	u.Path = strings.TrimPrefix(u.Path, prefix)
	// RawPath заполняется сервером только когда отличается от Path;
	// префикс валидирован и не содержит escape-последовательностей,
	// поэтому его можно срезать с обеих форм одинаково.
	if u.RawPath != "" {
		u.RawPath = strings.TrimPrefix(u.RawPath, prefix)
	}
}

// matches проверяет, обслуживает ли маршрут данный путь.
// Совпадением считается либо точное равенство, либо префикс,
// заканчивающийся на границе сегмента: /pay не должен ловить /payments.
func (e *entry) matches(path string) bool {
	if !strings.HasPrefix(path, e.prefix) {
		return false
	}
	rest := path[len(e.prefix):]
	return rest == "" || rest[0] == '/'
}
