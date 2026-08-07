package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"proxypath/internal/domain"
)

func testRegistry(t *testing.T, routes ...domain.Route) *Registry {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := NewRegistry(http.DefaultTransport, logger, Options{XForwarded: true})
	reg.Apply(routes)
	return reg
}

// TestProxyPreservesRequest проверяет главное требование: метод, путь,
// query, заголовки и тело доходят до upstream без изменений.
func TestProxyPreservesRequest(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		gotQuery  string
		gotAuth   string
		gotCookie string
		gotBody   string
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)

		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	reg := testRegistry(t, domain.Route{ID: 1, Path: "/payments", TargetURL: upstream.URL, Enabled: true})

	req := httptest.NewRequest(http.MethodPost, "/payments/v3/charges?limit=10&cursor=abc",
		strings.NewReader(`{"amount":100}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Cookie", "session=xyz")
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, req)

	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v3/charges" {
		t.Errorf("path = %q, want /v3/charges", gotPath)
	}
	if gotQuery != "limit=10&cursor=abc" {
		t.Errorf("query = %q, want limit=10&cursor=abc", gotQuery)
	}
	if gotAuth != "Bearer secret-token" {
		t.Errorf("authorization = %q", gotAuth)
	}
	if gotCookie != "session=xyz" {
		t.Errorf("cookie = %q", gotCookie)
	}
	if gotBody != `{"amount":100}` {
		t.Errorf("body = %q", gotBody)
	}

	res := rec.Result()
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusCreated {
		t.Errorf("status = %d, want 201", res.StatusCode)
	}
	if res.Header.Get("X-Upstream") != "yes" {
		t.Error("response headers are not passed through")
	}
	respBody, _ := io.ReadAll(res.Body)
	if string(respBody) != `{"ok":true}` {
		t.Errorf("response body = %q", respBody)
	}
}

// TestProxyMethods проверяет поддержку всех HTTP-методов.
func TestProxyMethods(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Method", r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	reg := testRegistry(t, domain.Route{ID: 1, Path: "/svc", TargetURL: upstream.URL, Enabled: true})

	methods := []string{
		http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodHead,
	}
	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			reg.ServeHTTP(rec, httptest.NewRequest(method, "/svc/ping", nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("X-Method"); got != method {
				t.Fatalf("upstream got method %q, want %q", got, method)
			}
		})
	}
}

// TestLongestPrefixMatch: более длинный префикс имеет приоритет.
func TestLongestPrefixMatch(t *testing.T) {
	reg := testRegistry(t,
		domain.Route{ID: 1, Path: "/api", TargetURL: "https://one.example.com"},
		domain.Route{ID: 2, Path: "/api/v2", TargetURL: "https://two.example.com"},
	)

	cases := map[string]int64{
		"/api/users":    1,
		"/api/v2/users": 2,
		"/api":          1,
		"/api/v2":       2,
	}
	for path, wantID := range cases {
		e := reg.lookup(path)
		if e == nil {
			t.Fatalf("%s: маршрут не найден", path)
		}
		if e.id != wantID {
			t.Errorf("%s: сработал маршрут %d, ожидался %d", path, e.id, wantID)
		}
	}
}

// TestPrefixMatchesOnSegmentBoundary: /pay не должен перехватывать /payments.
func TestPrefixMatchesOnSegmentBoundary(t *testing.T) {
	reg := testRegistry(t, domain.Route{ID: 1, Path: "/pay", TargetURL: "https://example.com"})

	if reg.lookup("/payments/v3") != nil {
		t.Error("/pay не должен совпадать с /payments/v3")
	}
	if reg.lookup("/pay/v3") == nil {
		t.Error("/pay должен совпадать с /pay/v3")
	}
}

// TestUnknownPathReturns404 проверяет поведение при отсутствии маршрута.
func TestUnknownPathReturns404(t *testing.T) {
	reg := testRegistry(t)

	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/unknown", nil))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// TestStripPrefix проверяет склейку путей, включая percent-encoding.
func TestStripPrefix(t *testing.T) {
	cases := []struct {
		name       string
		requestURI string
		prefix     string
		target     string
		wantPath   string
		wantRaw    string
	}{
		{"обычный путь", "/svc/v1/users", "/svc", "https://api.example.com", "/v1/users", ""},
		{"точное совпадение", "/svc", "/svc", "https://api.example.com", "/", ""},
		{"target с базовым путём", "/svc/users", "/svc", "https://api.example.com/base", "/base/users", ""},
		{"кодированный сегмент", "/svc/a%2Fb", "/svc", "https://api.example.com", "/a/b", "/a%2Fb"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.requestURI, nil)
			target, err := url.Parse(tc.target)
			if err != nil {
				t.Fatal(err)
			}

			out := req.Clone(req.Context())
			stripPrefix(out.URL, tc.prefix)

			// Повторяем склейку так же, как это делает ProxyRequest.SetURL.
			joined := *target
			joined.Path, joined.RawPath = joinPaths(target, out.URL)

			if joined.Path != tc.wantPath {
				t.Errorf("path = %q, want %q", joined.Path, tc.wantPath)
			}
			if joined.RawPath != tc.wantRaw {
				t.Errorf("rawpath = %q, want %q", joined.RawPath, tc.wantRaw)
			}
		})
	}
}

// joinPaths повторяет логику httputil (недоступную снаружи) для теста.
func joinPaths(a, b *url.URL) (string, string) {
	if a.RawPath == "" && b.RawPath == "" {
		return singleJoin(a.Path, b.Path), ""
	}
	apath, bpath := a.EscapedPath(), b.EscapedPath()
	aslash := strings.HasSuffix(apath, "/")
	bslash := strings.HasPrefix(bpath, "/")
	switch {
	case aslash && bslash:
		return a.Path + b.Path[1:], apath + bpath[1:]
	case !aslash && !bslash:
		return a.Path + "/" + b.Path, apath + "/" + bpath
	}
	return a.Path + b.Path, apath + bpath
}

func singleJoin(a, b string) string {
	aslash := strings.HasSuffix(a, "/")
	bslash := strings.HasPrefix(b, "/")
	switch {
	case aslash && bslash:
		return a + b[1:]
	case !aslash && !bslash:
		return a + "/" + b
	}
	return a + b
}
