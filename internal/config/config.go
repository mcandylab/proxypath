// Package config загружает и валидирует конфигурацию приложения из окружения
// (и опционально из .env файла).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// CookieSecureMode определяет, выставлять ли флаг Secure у cookie.
type CookieSecureMode string

const (
	// CookieSecureAuto — Secure выставляется, если запрос пришёл по HTTPS
	// напрямую или через reverse proxy (X-Forwarded-Proto: https).
	CookieSecureAuto CookieSecureMode = "auto"
	CookieSecureOn   CookieSecureMode = "true"
	CookieSecureOff  CookieSecureMode = "false"
)

// Config — полная конфигурация приложения.
type Config struct {
	// HTTP сервер
	Host            string
	Port            string
	ShutdownTimeout time.Duration

	// Админ-доступ
	AdminLogin    string
	AdminPassword string

	// Сессии
	SessionSecret string
	SessionTTL    time.Duration
	CookieSecure  CookieSecureMode

	// Хранилище
	DatabasePath string

	// Логирование
	LogLevel  slog.Level
	LogFormat string // text | json

	// Проксирование
	ProxyXForwarded    bool          // добавлять X-Forwarded-For/Host/Proto
	ProxyDialTimeout   time.Duration // таймаут установки TCP-соединения с upstream
	ProxyIdleConnTTL   time.Duration // время жизни idle-соединения в пуле
	ProxyMaxIdleConns  int
	ProxyTLSSkipVerify bool // отключить проверку TLS-сертификата upstream (не для prod)
}

// Addr возвращает адрес для http.Server.
func (c *Config) Addr() string {
	return net.JoinHostPort(c.Host, c.Port)
}

// Load читает .env (если он есть) и собирает конфигурацию из переменных окружения.
// Переменные, уже присутствующие в окружении, имеют приоритет над .env —
// это важно для запуска в Docker/systemd.
func Load() (*Config, error) {
	envFile := getEnv("ENV_FILE", ".env")
	if err := godotenv.Load(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Отсутствие .env — не ошибка: конфигурация может прийти целиком из окружения.
		if _, statErr := os.Stat(envFile); statErr == nil {
			return nil, fmt.Errorf("read %s: %w", envFile, err)
		}
	}

	cfg := &Config{
		Host:               getEnv("HOST", "0.0.0.0"),
		Port:               getEnv("PORT", "8080"),
		ShutdownTimeout:    getDuration("SHUTDOWN_TIMEOUT", 15*time.Second),
		AdminLogin:         getEnv("ADMIN_LOGIN", ""),
		AdminPassword:      getEnv("ADMIN_PASSWORD", ""),
		SessionSecret:      getEnv("SESSION_SECRET", ""),
		SessionTTL:         getDuration("SESSION_TTL", 24*time.Hour),
		CookieSecure:       CookieSecureMode(strings.ToLower(getEnv("SESSION_COOKIE_SECURE", string(CookieSecureAuto)))),
		DatabasePath:       getEnv("DATABASE_PATH", "data/data.db"),
		LogLevel:           parseLevel(getEnv("LOG_LEVEL", "info")),
		LogFormat:          strings.ToLower(getEnv("LOG_FORMAT", "text")),
		ProxyXForwarded:    getBool("PROXY_X_FORWARDED", true),
		ProxyDialTimeout:   getDuration("PROXY_DIAL_TIMEOUT", 10*time.Second),
		ProxyIdleConnTTL:   getDuration("PROXY_IDLE_CONN_TIMEOUT", 90*time.Second),
		ProxyMaxIdleConns:  getInt("PROXY_MAX_IDLE_CONNS", 100),
		ProxyTLSSkipVerify: getBool("PROXY_TLS_SKIP_VERIFY", false),
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	var problems []string

	if c.Port == "" {
		problems = append(problems, "PORT не задан")
	}
	if c.AdminLogin == "" {
		problems = append(problems, "ADMIN_LOGIN обязателен")
	}
	if c.AdminPassword == "" {
		problems = append(problems, "ADMIN_PASSWORD обязателен")
	}
	if len(c.AdminPassword) < 8 {
		problems = append(problems, "ADMIN_PASSWORD должен быть не короче 8 символов")
	}
	if c.SessionSecret == "" {
		problems = append(problems, "SESSION_SECRET обязателен")
	}
	// Секрет используется как HMAC-ключ для подписи сессионных cookie.
	if len(c.SessionSecret) < 32 {
		problems = append(problems, "SESSION_SECRET должен быть не короче 32 символов (сгенерируйте: openssl rand -hex 32)")
	}
	if c.DatabasePath == "" {
		problems = append(problems, "DATABASE_PATH обязателен")
	}
	switch c.CookieSecure {
	case CookieSecureAuto, CookieSecureOn, CookieSecureOff:
	default:
		problems = append(problems, "SESSION_COOKIE_SECURE должен быть auto|true|false")
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		problems = append(problems, "LOG_FORMAT должен быть text|json")
	}

	if len(problems) > 0 {
		return fmt.Errorf("некорректная конфигурация:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return b
}

func getInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func getDuration(key string, def time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return d
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
