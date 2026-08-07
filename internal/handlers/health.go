package handlers

import (
	"io"
	"net/http"
)

// Health — endpoint для проверки живости приложения (Docker healthcheck,
// systemd, балансировщик). Всегда отдаёт "OK".
func Health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "OK")
}
