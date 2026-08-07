package session

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestSessionRoundTrip(t *testing.T) {
	mgr := NewManager(testSecret, time.Hour, SecureOff)

	rec := httptest.NewRecorder()
	mgr.Issue(rec, httptest.NewRequest(http.MethodPost, "/admin/login", nil), "admin")

	cookie := findCookie(t, rec, CookieName)
	if !cookie.HttpOnly {
		t.Error("cookie сессии должна быть HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Error("cookie сессии должна быть SameSite=Lax")
	}

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(cookie)

	s, err := mgr.Load(req)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Username != "admin" {
		t.Errorf("username = %q, want admin", s.Username)
	}
}

func TestSessionRejectsTamperedCookie(t *testing.T) {
	mgr := NewManager(testSecret, time.Hour, SecureOff)

	rec := httptest.NewRecorder()
	mgr.Issue(rec, httptest.NewRequest(http.MethodPost, "/admin/login", nil), "admin")
	cookie := findCookie(t, rec, CookieName)

	// Подменяем полезную нагрузку, оставляя подпись прежней.
	payload, sig, _ := strings.Cut(cookie.Value, ".")
	tampered := &http.Cookie{Name: CookieName, Value: payload[:len(payload)-2] + "AA." + sig}

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(tampered)

	if _, err := mgr.Load(req); err == nil {
		t.Error("подделанная cookie не должна проходить проверку")
	}
}

func TestSessionRejectsForeignSecret(t *testing.T) {
	issuer := NewManager(testSecret, time.Hour, SecureOff)
	verifier := NewManager("ffffffffffffffffffffffffffffffff", time.Hour, SecureOff)

	rec := httptest.NewRecorder()
	issuer.Issue(rec, httptest.NewRequest(http.MethodPost, "/admin/login", nil), "admin")

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(findCookie(t, rec, CookieName))

	if _, err := verifier.Load(req); err == nil {
		t.Error("cookie, подписанная другим секретом, не должна приниматься")
	}
}

func TestSessionExpires(t *testing.T) {
	mgr := NewManager(testSecret, -time.Minute, SecureOff)
	// Отрицательный TTL нормализуется, поэтому проверяем декодирование
	// значения с уже истёкшим сроком напрямую.
	expired := NewManager(testSecret, time.Hour, SecureOff)
	value := expired.encode(Session{
		Username:  "admin",
		IssuedAt:  time.Now().Add(-2 * time.Hour),
		ExpiresAt: time.Now().Add(-time.Hour),
	})

	if _, err := mgr.decode(value); err == nil {
		t.Error("просроченная сессия не должна приниматься")
	}
}

func TestCSRF(t *testing.T) {
	mgr := NewManager(testSecret, time.Hour, SecureOff)

	rec := httptest.NewRecorder()
	token := mgr.EnsureCSRFToken(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	cookie := findCookie(t, rec, CSRFCookieName)

	form := strings.NewReader(CSRFFieldName + "=" + token)
	req := httptest.NewRequest(http.MethodPost, "/admin/routes", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)

	if !mgr.VerifyCSRF(req) {
		t.Error("корректный CSRF-токен должен проходить проверку")
	}

	bad := httptest.NewRequest(http.MethodPost, "/admin/routes",
		strings.NewReader(CSRFFieldName+"=wrong"))
	bad.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bad.AddCookie(cookie)

	if mgr.VerifyCSRF(bad) {
		t.Error("неверный CSRF-токен не должен проходить проверку")
	}

	noCookie := httptest.NewRequest(http.MethodPost, "/admin/routes",
		strings.NewReader(CSRFFieldName+"="+token))
	noCookie.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if mgr.VerifyCSRF(noCookie) {
		t.Error("без cookie проверка CSRF должна падать")
	}
}

func TestSecureAutoDetectsHTTPS(t *testing.T) {
	mgr := NewManager(testSecret, time.Hour, SecureAuto)

	plain := httptest.NewRequest(http.MethodGet, "/admin", nil)
	if mgr.secure(plain) {
		t.Error("по HTTP флаг Secure выставляться не должен")
	}

	behindProxy := httptest.NewRequest(http.MethodGet, "/admin", nil)
	behindProxy.Header.Set("X-Forwarded-Proto", "https")
	if !mgr.secure(behindProxy) {
		t.Error("при X-Forwarded-Proto=https флаг Secure должен выставляться")
	}
}

func findCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("cookie %q не найдена", name)
	return nil
}
