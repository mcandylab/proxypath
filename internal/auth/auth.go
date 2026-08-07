// Package auth отвечает за проверку учётных данных единственного
// администратора и защиту формы входа от перебора.
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Authenticator проверяет логин и пароль администратора из конфигурации.
type Authenticator struct {
	loginHash    [sha256.Size]byte
	passwordHash [sha256.Size]byte
	login        string
}

// NewAuthenticator создаёт проверяющий учётные данные объект.
//
// Сравниваются SHA-256 хэши: это даёт постоянное время сравнения
// независимо от длины введённых значений.
func NewAuthenticator(login, password string) *Authenticator {
	return &Authenticator{
		login:        login,
		loginHash:    sha256.Sum256([]byte(login)),
		passwordHash: sha256.Sum256([]byte(password)),
	}
}

// Login возвращает логин администратора.
func (a *Authenticator) Login() string { return a.login }

// Verify проверяет пару логин/пароль.
func (a *Authenticator) Verify(login, password string) bool {
	gotLogin := sha256.Sum256([]byte(login))
	gotPassword := sha256.Sum256([]byte(password))

	// Обе проверки выполняются всегда — без раннего выхода,
	// чтобы не давать сигнала о том, какое поле неверно.
	okLogin := subtle.ConstantTimeCompare(gotLogin[:], a.loginHash[:])
	okPassword := subtle.ConstantTimeCompare(gotPassword[:], a.passwordHash[:])
	return okLogin&okPassword == 1
}

// RateLimiter ограничивает число неудачных попыток входа с одного IP.
type RateLimiter struct {
	mu       sync.Mutex
	attempts map[string]*bucket
	limit    int
	window   time.Duration
}

type bucket struct {
	count     int
	expiresAt time.Time
}

// NewRateLimiter создаёт лимитер: не более limit неудачных попыток
// за окно window с одного IP-адреса.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		attempts: make(map[string]*bucket),
		limit:    limit,
		window:   window,
	}
}

// Allowed сообщает, можно ли принять ещё одну попытку входа с этого IP.
func (l *RateLimiter) Allowed(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.cleanup()
	b, ok := l.attempts[ip]
	return !ok || b.count < l.limit
}

// Fail фиксирует неудачную попытку входа.
func (l *RateLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.cleanup()
	b, ok := l.attempts[ip]
	if !ok {
		l.attempts[ip] = &bucket{count: 1, expiresAt: time.Now().Add(l.window)}
		return
	}
	b.count++
	b.expiresAt = time.Now().Add(l.window)
}

// Reset очищает счётчик после успешного входа.
func (l *RateLimiter) Reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

// cleanup удаляет протухшие записи; вызывается под удерживаемым мьютексом.
func (l *RateLimiter) cleanup() {
	now := time.Now()
	for ip, b := range l.attempts {
		if now.After(b.expiresAt) {
			delete(l.attempts, ip)
		}
	}
}

// ClientIP определяет IP клиента с учётом того, что приложение обычно
// стоит за nginx/traefik.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
