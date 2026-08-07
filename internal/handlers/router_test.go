package handlers_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"proxypath/internal/auth"
	"proxypath/internal/handlers"
	"proxypath/internal/proxy"
	"proxypath/internal/repository"
	"proxypath/internal/service"
	"proxypath/internal/session"
	"proxypath/internal/templates"
	"proxypath/migrations"
	"proxypath/web"
)

const (
	testLogin    = "admin"
	testPassword = "test-password"
	testSecret   = "0123456789abcdef0123456789abcdef"
)

// newTestApp поднимает приложение целиком на временной SQLite-базе.
func newTestApp(t *testing.T) http.Handler {
	t.Helper()

	db, err := repository.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := repository.Migrate(context.Background(), db, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	opts := proxy.Options{XForwarded: true}
	registry := proxy.NewRegistry(proxy.NewTransport(opts), logger, opts)

	routeService := service.NewRouteService(repository.NewRouteRepository(db), registry, logger)
	routeService.Reload(context.Background())

	tpl, err := templates.New(web.Templates())
	if err != nil {
		t.Fatalf("templates: %v", err)
	}

	sessions := session.NewManager(testSecret, time.Hour, session.SecureOff)

	return handlers.NewRouter(handlers.RouterDeps{
		Admin: handlers.NewAdminHandler(
			routeService, tpl, sessions,
			auth.NewAuthenticator(testLogin, testPassword),
			auth.NewRateLimiter(100, time.Minute),
			logger,
		),
		Proxy:    registry,
		Sessions: sessions,
		Static:   web.Static(),
		Logger:   logger,
	})
}

// client хранит cookie между запросами, имитируя браузер.
type client struct {
	t       *testing.T
	handler http.Handler
	cookies map[string]string
}

func newClient(t *testing.T, handler http.Handler) *client {
	return &client{t: t, handler: handler, cookies: map[string]string{}}
}

func (c *client) do(req *http.Request) *http.Response {
	c.t.Helper()
	for name, value := range c.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}

	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)

	res := rec.Result()
	for _, cookie := range res.Cookies() {
		if cookie.MaxAge < 0 {
			delete(c.cookies, cookie.Name)
			continue
		}
		c.cookies[cookie.Name] = cookie.Value
	}
	return res
}

func (c *client) get(target string) *http.Response {
	return c.do(httptest.NewRequest(http.MethodGet, target, nil))
}

func (c *client) postForm(target string, values url.Values) *http.Response {
	if token, ok := c.cookies[session.CSRFCookieName]; ok {
		values.Set(session.CSRFFieldName, token)
	}
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.do(req)
}

func (c *client) login() {
	c.t.Helper()
	c.get("/admin/login") // получаем CSRF-cookie

	res := c.postForm("/admin/login", url.Values{
		"login":    {testLogin},
		"password": {testPassword},
	})
	if res.StatusCode != http.StatusSeeOther {
		c.t.Fatalf("login: status = %d, want 303", res.StatusCode)
	}
}

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestApp(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "OK" {
		t.Errorf("body = %q, want OK", got)
	}
}

// TestAdminRequiresAuth: без сессии админка недоступна.
func TestAdminRequiresAuth(t *testing.T) {
	app := newTestApp(t)

	for _, target := range []string{"/admin", "/admin/routes/new", "/admin/routes/1/edit"} {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))

		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s: status = %d, ожидался редирект на логин", target, rec.Code)
		}
		if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/admin/login") {
			t.Errorf("%s: Location = %q", target, loc)
		}
	}
}

// TestCSRFRequired: POST без токена отклоняется.
func TestCSRFRequired(t *testing.T) {
	c := newClient(t, newTestApp(t))
	c.login()

	req := httptest.NewRequest(http.MethodPost, "/admin/routes",
		strings.NewReader("path=/x&target_url=https://example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if res := c.do(req); res.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", res.StatusCode)
	}
}

func TestLoginWithWrongPassword(t *testing.T) {
	c := newClient(t, newTestApp(t))
	c.get("/admin/login")

	res := c.postForm("/admin/login", url.Values{
		"login":    {testLogin},
		"password": {"wrong"},
	})
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", res.StatusCode)
	}
	if _, ok := c.cookies[session.CookieName]; ok {
		t.Error("сессия не должна выдаваться при неверном пароле")
	}
}

// TestRouteAppliedImmediately — ключевое требование задачи: созданный
// через веб-интерфейс маршрут начинает работать без перезапуска.
func TestRouteAppliedImmediately(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Echo-Path", r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "upstream ok")
	}))
	defer upstream.Close()

	app := newTestApp(t)
	c := newClient(t, app)
	c.login()

	// До создания маршрута — 404.
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/svc/v1/ping", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("до создания маршрута status = %d, want 404", rec.Code)
	}

	res := c.postForm("/admin/routes", url.Values{
		"path":       {"/svc"},
		"target_url": {upstream.URL},
		"enabled":    {"1"},
	})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("создание маршрута: status = %d, want 303", res.StatusCode)
	}

	// Сразу после создания — маршрут работает.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/svc/v1/ping", strings.NewReader("{}")))
	if rec.Code != http.StatusOK {
		t.Fatalf("после создания status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Echo-Path"); got != "/v1/ping" {
		t.Errorf("upstream получил путь %q, want /v1/ping", got)
	}

	// Выключаем маршрут — он перестаёт обслуживать запросы.
	id := extractRouteID(t, c)
	if res := c.postForm("/admin/routes/"+id+"/toggle", url.Values{}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("toggle: status = %d, want 303", res.StatusCode)
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/svc/v1/ping", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("после выключения status = %d, want 404", rec.Code)
	}

	// Удаляем маршрут.
	if res := c.postForm("/admin/routes/"+id+"/delete", url.Values{}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete: status = %d, want 303", res.StatusCode)
	}

	body := readBody(t, c.get("/admin"))
	if strings.Contains(body, upstream.URL) {
		t.Error("удалённый маршрут всё ещё отображается в списке")
	}
}

// TestProxyPreservesStatusWithExpectContinue: при Expect: 100-continue
// клиент должен получить настоящий статус upstream'а, а не 100/200.
// Проверяется на настоящем http.Server — httptest.NewRequest этот обмен
// не воспроизводит.
func TestProxyPreservesStatusWithExpectContinue(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Body-Len", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusTeapot)
	}))
	defer upstream.Close()

	app := newTestApp(t)
	c := newClient(t, app)
	c.login()

	res := c.postForm("/admin/routes", url.Values{
		"path":       {"/svc"},
		"target_url": {upstream.URL},
		"enabled":    {"1"},
	})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("создание маршрута: status = %d, want 303", res.StatusCode)
	}

	front := httptest.NewServer(app)
	defer front.Close()

	payload := strings.Repeat("x", 128<<10)
	req, err := http.NewRequest(http.MethodPost, front.URL+"/svc/upload", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Expect", "100-continue")
	req.Header.Set("Content-Type", "application/octet-stream")

	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = got.Body.Close() }()

	if got.StatusCode != http.StatusTeapot {
		t.Errorf("status = %d, want 418 (статус upstream потерян)", got.StatusCode)
	}
	if want := strconv.Itoa(len(payload)); got.Header.Get("X-Body-Len") != want {
		t.Errorf("upstream получил %s байт, want %s", got.Header.Get("X-Body-Len"), want)
	}
}

func TestRouteValidationErrors(t *testing.T) {
	c := newClient(t, newTestApp(t))
	c.login()

	cases := []struct {
		name   string
		values url.Values
	}{
		{"без ведущего слэша", url.Values{"path": {"svc"}, "target_url": {"https://api.example.com"}}},
		{"пробел в пути", url.Values{"path": {"/my svc"}, "target_url": {"https://api.example.com"}}},
		{"зарезервированный путь", url.Values{"path": {"/admin"}, "target_url": {"https://api.example.com"}}},
		{"невалидный target", url.Values{"path": {"/svc"}, "target_url": {"not-a-url"}}},
		{"traversal", url.Values{"path": {"/../etc"}, "target_url": {"https://api.example.com"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := c.postForm("/admin/routes", tc.values)
			if res.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", res.StatusCode)
			}
		})
	}
}

func TestDuplicatePathRejected(t *testing.T) {
	c := newClient(t, newTestApp(t))
	c.login()

	values := url.Values{"path": {"/svc"}, "target_url": {"https://api.example.com"}, "enabled": {"1"}}
	if res := c.postForm("/admin/routes", values); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("первое создание: status = %d, want 303", res.StatusCode)
	}
	if res := c.postForm("/admin/routes", values); res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("дубликат: status = %d, want 422", res.StatusCode)
	}
}

// routeIDPattern находит ID маршрута в ссылке «Изменить».
var routeIDPattern = regexp.MustCompile(`/admin/routes/(\d+)/edit`)

// extractRouteID достаёт ID первого маршрута со страницы списка.
func extractRouteID(t *testing.T, c *client) string {
	t.Helper()

	match := routeIDPattern.FindStringSubmatch(readBody(t, c.get("/admin")))
	if match == nil {
		t.Fatal("на странице нет ссылок на маршруты")
	}
	return match[1]
}

func readBody(t *testing.T, res *http.Response) string {
	t.Helper()
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(body)
}
