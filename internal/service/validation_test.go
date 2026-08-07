package service

import "testing"

func TestValidatePath(t *testing.T) {
	valid := []string{"/github", "/my-service", "/api/v2", "/a", "/x_y.z~1"}
	for _, path := range valid {
		if msg := validatePath(path); msg != "" {
			t.Errorf("validatePath(%q) = %q, ожидался валидный путь", path, msg)
		}
	}

	invalid := map[string]string{
		"":               "пустой путь",
		"github":         "без ведущего слэша",
		"/":              "корень зарезервирован",
		"/my service":    "пробел",
		"/a//b":          "пустой сегмент",
		"/../etc/passwd": "directory traversal",
		"/a/./b":         "точечный сегмент",
		"/admin":         "зарезервированный префикс",
		"/admin/routes":  "вложенный зарезервированный префикс",
		"/health":        "зарезервированный healthcheck",
		"/static":        "зарезервированная статика",
		"/api?x=1":       "query в пути",
		"/api#frag":      "якорь в пути",
		"/пример":        "не-ASCII",
		"/a%2Fb":         "percent-encoding",
		"/back\\slash":   "обратный слэш",
	}
	for path, reason := range invalid {
		if msg := validatePath(path); msg == "" {
			t.Errorf("validatePath(%q) прошёл валидацию, хотя это %s", path, reason)
		}
	}
}

func TestValidateTargetURL(t *testing.T) {
	valid := []string{
		"https://api.github.com",
		"http://localhost:9000",
		"https://api.example.com/base",
		"https://api.example.com/base?version=2",
	}
	for _, raw := range valid {
		if msg := validateTargetURL(raw); msg != "" {
			t.Errorf("validateTargetURL(%q) = %q, ожидался валидный URL", raw, msg)
		}
	}

	invalid := map[string]string{
		"":                          "пустое значение",
		"api.github.com":            "без схемы",
		"ftp://files.example.com":   "неподдерживаемая схема",
		"https://":                  "без хоста",
		"https://user:pw@api.x.com": "userinfo",
		"https://api.x.com/#frag":   "якорь",
		"https://api x.com":         "пробел",
	}
	for raw, reason := range invalid {
		if msg := validateTargetURL(raw); msg == "" {
			t.Errorf("validateTargetURL(%q) прошёл валидацию, хотя это %s", raw, reason)
		}
	}
}

func TestNormalize(t *testing.T) {
	if got := NormalizePath("  /github/  "); got != "/github" {
		t.Errorf("NormalizePath = %q, want /github", got)
	}
	if got := NormalizeTargetURL(" https://api.github.com/ "); got != "https://api.github.com" {
		t.Errorf("NormalizeTargetURL = %q, want https://api.github.com", got)
	}
}
