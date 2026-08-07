// Package session реализует stateless cookie-сессии, подписанные HMAC-SHA256.
//
// Состояние на сервере не хранится: значение cookie содержит имя пользователя
// и срок жизни, а подпись гарантирует, что клиент их не подменил. Такой
// подход не требует таблицы сессий и переживает перезапуск приложения.
package session

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// CookieName — имя cookie сессии.
	CookieName = "proxypath_session"
	// version позволяет в будущем инвалидировать формат значения.
	version = "v1"
)

// ErrInvalidSession возвращается, если cookie отсутствует, повреждена,
// подделана или просрочена.
var ErrInvalidSession = errors.New("invalid session")

// SecureMode определяет политику флага Secure у cookie.
type SecureMode string

const (
	SecureAuto SecureMode = "auto"
	SecureOn   SecureMode = "true"
	SecureOff  SecureMode = "false"
)

// Session — полезная нагрузка сессии.
type Session struct {
	Username  string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// Manager выпускает и проверяет сессионные cookie.
type Manager struct {
	secret     []byte
	ttl        time.Duration
	secureMode SecureMode
}

// NewManager создаёт менеджер сессий.
func NewManager(secret string, ttl time.Duration, secureMode SecureMode) *Manager {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Manager{secret: []byte(secret), ttl: ttl, secureMode: secureMode}
}

// Issue выставляет клиенту подписанную cookie сессии.
func (m *Manager) Issue(w http.ResponseWriter, r *http.Request, username string) {
	now := time.Now().UTC()
	s := Session{Username: username, IssuedAt: now, ExpiresAt: now.Add(m.ttl)}

	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    m.encode(s),
		Path:     "/",
		Expires:  s.ExpiresAt,
		MaxAge:   int(m.ttl.Seconds()),
		HttpOnly: true,                 // недоступна из JavaScript
		Secure:   m.secure(r),          // только по HTTPS
		SameSite: http.SameSiteLaxMode, // базовая защита от CSRF
	})
}

// Destroy немедленно аннулирует cookie сессии.
func (m *Manager) Destroy(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   m.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// Load читает и проверяет сессию из запроса.
func (m *Manager) Load(r *http.Request) (Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	return m.decode(c.Value)
}

// encode формирует значение вида: base64(payload).base64(hmac).
func (m *Manager) encode(s Session) string {
	payload := strings.Join([]string{
		version,
		base64.RawURLEncoding.EncodeToString([]byte(s.Username)),
		strconv.FormatInt(s.IssuedAt.Unix(), 10),
		strconv.FormatInt(s.ExpiresAt.Unix(), 10),
		randomToken(9), // «соль», делающая каждую сессию уникальной
	}, "|")

	raw := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return raw + "." + base64.RawURLEncoding.EncodeToString(m.sign(raw))
}

func (m *Manager) decode(value string) (Session, error) {
	raw, sig, ok := strings.Cut(value, ".")
	if !ok {
		return Session{}, ErrInvalidSession
	}

	gotSig, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	// Сравнение за константное время исключает timing-атаку на подпись.
	if !hmac.Equal(gotSig, m.sign(raw)) {
		return Session{}, ErrInvalidSession
	}

	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return Session{}, ErrInvalidSession
	}

	parts := strings.Split(string(payload), "|")
	if len(parts) != 5 || parts[0] != version {
		return Session{}, ErrInvalidSession
	}

	username, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	issuedAt, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	expiresAt, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	if time.Now().Unix() >= expiresAt {
		return Session{}, ErrInvalidSession
	}

	return Session{
		Username:  string(username),
		IssuedAt:  time.Unix(issuedAt, 0).UTC(),
		ExpiresAt: time.Unix(expiresAt, 0).UTC(),
	}, nil
}

func (m *Manager) sign(raw string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(raw))
	return mac.Sum(nil)
}

// secure решает, ставить ли флаг Secure. В режиме auto приложение
// определяет HTTPS по прямому TLS-соединению либо по заголовку
// X-Forwarded-Proto, который проставляет nginx/traefik.
func (m *Manager) secure(r *http.Request) bool {
	switch m.secureMode {
	case SecureOn:
		return true
	case SecureOff:
		return false
	default:
		return IsHTTPS(r)
	}
}

// IsHTTPS определяет, пришёл ли запрос по HTTPS (в т.ч. через reverse proxy).
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		// Значение может быть списком: "https, http".
		first, _, _ := strings.Cut(proto, ",")
		return strings.EqualFold(strings.TrimSpace(first), "https")
	}
	return false
}

// randomToken возвращает криптостойкую случайную строку.
func randomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand на поддерживаемых платформах не отказывает;
		// если это случилось — продолжать работу небезопасно.
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// --- контекст запроса ---

type sessionKey struct{}

// WithSession кладёт сессию в контекст запроса.
func WithSession(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, sessionKey{}, s)
}

// FromContext достаёт сессию из контекста.
func FromContext(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(sessionKey{}).(Session)
	return s, ok
}
