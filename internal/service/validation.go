package service

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// ValidationError — ошибки валидации формы, сгруппированные по полям.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %s", k, e.Fields[k]))
	}
	return "validation failed (" + strings.Join(parts, "; ") + ")"
}

func newValidationError() *ValidationError {
	return &ValidationError{Fields: make(map[string]string, 2)}
}

func (e *ValidationError) add(field, msg string) {
	if _, exists := e.Fields[field]; !exists {
		e.Fields[field] = msg
	}
}

func (e *ValidationError) empty() bool { return len(e.Fields) == 0 }

// reservedPrefixes — пути, занятые самим приложением. Маршрут с таким
// префиксом никогда не получил бы трафик и мог бы «затенить» админку.
var reservedPrefixes = []string{"/admin", "/health", "/static"}

const maxPathLength = 255

// NormalizePath приводит путь к каноничному виду: убирает пробелы по краям
// и завершающий слэш.
func NormalizePath(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	return path
}

// NormalizeTargetURL убирает пробелы и завершающий слэш у целевого URL.
func NormalizeTargetURL(raw string) string {
	raw = strings.TrimSpace(raw)
	return strings.TrimRight(raw, "/")
}

// validatePath проверяет путь-префикс маршрута.
//
// Требования: начинается с "/", не содержит пробелов, уникален (проверяется
// отдельно, в БД), состоит из безопасных сегментов. Запрет на "." и ".."
// вместе с очисткой путей в http.ServeMux закрывает directory traversal.
func validatePath(path string) string {
	if path == "" {
		return "Укажите путь"
	}
	if !strings.HasPrefix(path, "/") {
		return `Путь должен начинаться с "/"`
	}
	if path == "/" {
		return "Корневой путь занять нельзя — укажите префикс, например /github"
	}
	if len(path) > maxPathLength {
		return fmt.Sprintf("Путь не может быть длиннее %d символов", maxPathLength)
	}
	if strings.ContainsAny(path, " \t\n\r") {
		return "Путь не должен содержать пробелов"
	}
	if strings.ContainsAny(path, "?#%\\") {
		return "Путь не должен содержать символы ? # % \\"
	}

	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		switch segment {
		case "":
			return "Путь не должен содержать пустых сегментов (//)"
		case ".", "..":
			return `Путь не должен содержать "." и ".."`
		}
		for _, r := range segment {
			if !isAllowedPathRune(r) {
				return "Путь может содержать только латиницу, цифры и символы - _ . ~"
			}
		}
	}

	for _, reserved := range reservedPrefixes {
		if path == reserved || strings.HasPrefix(path, reserved+"/") {
			return fmt.Sprintf("Путь %s зарезервирован приложением", reserved)
		}
	}
	return ""
}

func isAllowedPathRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == '-', r == '_', r == '.', r == '~':
		return true
	default:
		return false
	}
}

// validateTargetURL проверяет, что целевой адрес — абсолютный http(s) URL.
func validateTargetURL(raw string) string {
	if raw == "" {
		return "Укажите Target URL"
	}
	if strings.ContainsAny(raw, " \t\n\r") {
		return "Target URL не должен содержать пробелов"
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "Некорректный URL"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "Target URL должен начинаться с http:// или https://"
	}
	if u.Host == "" {
		return "В Target URL отсутствует хост, например https://api.example.com"
	}
	if u.User != nil {
		return "Логин и пароль в Target URL не поддерживаются — используйте заголовок Authorization"
	}
	if u.Fragment != "" {
		return "Target URL не должен содержать якорь (#...)"
	}
	return ""
}
