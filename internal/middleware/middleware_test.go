package middleware

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// statusSpy фиксирует все вызовы WriteHeader, включая 1xx, — в отличие от
// httptest.ResponseRecorder, который запоминает только первый статус.
type statusSpy struct {
	header   http.Header
	statuses []int
	body     []byte
}

func newStatusSpy() *statusSpy { return &statusSpy{header: http.Header{}} }

func (s *statusSpy) Header() http.Header    { return s.header }
func (s *statusSpy) WriteHeader(status int) { s.statuses = append(s.statuses, status) }
func (s *statusSpy) Write(b []byte) (int, error) {
	s.body = append(s.body, b...)
	return len(b), nil
}

// TestRecorderPassesThroughInformationalResponses: 1xx не должен «съедать»
// финальный статус. Именно так ведёт себя httputil.ReverseProxy, когда
// клиент прислал Expect: 100-continue или upstream ответил 103 Early Hints.
func TestRecorderPassesThroughInformationalResponses(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusContinue)
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "final")
	})

	spy := newStatusSpy()
	Chain(handler, Logger(discardLogger())).
		ServeHTTP(spy, httptest.NewRequest(http.MethodGet, "/", nil))

	want := []int{http.StatusContinue, http.StatusEarlyHints, http.StatusTeapot}
	if len(spy.statuses) != len(want) {
		t.Fatalf("статусы = %v, want %v", spy.statuses, want)
	}
	for i, status := range want {
		if spy.statuses[i] != status {
			t.Fatalf("статусы = %v, want %v", spy.statuses, want)
		}
	}
	if string(spy.body) != "final" {
		t.Errorf("body = %q, want final", spy.body)
	}
}

// TestRecorderKeepsFirstFinalStatus: повторный WriteHeader игнорируется.
func TestRecorderKeepsFirstFinalStatus(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.WriteHeader(http.StatusInternalServerError)
	})

	rec := httptest.NewRecorder()
	Chain(handler, Logger(discardLogger())).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d, want 201", rec.Code)
	}
}

// TestRecoverReturns500 проверяет, что паника не роняет процесс.
func TestRecoverReturns500(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})

	rec := httptest.NewRecorder()
	Chain(handler, Recover(discardLogger())).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// TestRecoverAfterHeadersSent: если ответ уже начат, повторный статус
// не пишется (иначе получим "superfluous WriteHeader").
func TestRecoverAfterHeadersSent(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "partial")
		panic("boom")
	})

	rec := httptest.NewRecorder()
	Chain(handler, Recover(discardLogger())).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "partial" {
		t.Errorf("body = %q, want partial", rec.Body.String())
	}
}
