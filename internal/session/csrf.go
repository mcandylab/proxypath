package session

import (
	"context"
	"crypto/subtle"
	"net/http"
	"time"
)

const (
	// CSRFCookieName — cookie с CSRF-токеном (double submit cookie).
	CSRFCookieName = "proxypath_csrf"
	// CSRFFieldName — имя скрытого поля формы с тем же токеном.
	CSRFFieldName = "csrf_token"
	// CSRFHeaderName — альтернатива полю формы для fetch/XHR-запросов.
	CSRFHeaderName = "X-CSRF-Token"

	csrfTokenBytes = 32
	csrfTTL        = 12 * time.Hour
)

type csrfKey struct{}

// EnsureCSRFToken возвращает CSRF-токен текущего клиента, при
// необходимости выпуская новый и выставляя cookie.
//
// Схема — «double submit cookie»: сервер сравнивает токен из cookie
// с токеном из формы. Вместе с SameSite=Lax это надёжно закрывает CSRF
// без хранения состояния на сервере.
func (m *Manager) EnsureCSRFToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(CSRFCookieName); err == nil && len(c.Value) >= 16 {
		return c.Value
	}

	token := randomToken(csrfTokenBytes)
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    token,
		Path:     "/",
		Expires:  time.Now().Add(csrfTTL),
		MaxAge:   int(csrfTTL.Seconds()),
		HttpOnly: true,
		Secure:   m.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
	return token
}

// VerifyCSRF проверяет совпадение токена из формы (или заголовка) с cookie.
func (m *Manager) VerifyCSRF(r *http.Request) bool {
	c, err := r.Cookie(CSRFCookieName)
	if err != nil || c.Value == "" {
		return false
	}

	sent := r.PostFormValue(CSRFFieldName)
	if sent == "" {
		sent = r.Header.Get(CSRFHeaderName)
	}
	if sent == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(sent)) == 1
}

// WithCSRFToken кладёт токен в контекст, чтобы шаблоны могли его отрисовать.
func WithCSRFToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, csrfKey{}, token)
}

// CSRFTokenFrom достаёт CSRF-токен из контекста.
func CSRFTokenFrom(ctx context.Context) string {
	token, _ := ctx.Value(csrfKey{}).(string)
	return token
}
