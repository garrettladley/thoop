package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestIDOptionsDoNotLeak(t *testing.T) {
	t.Parallel()

	const custom = "custom"
	withCustomID := func(m *RequestIDMiddleware) { m.IDFunc = func(*http.Request) string { return custom } }

	id := func(mw func(http.Handler) http.Handler) string {
		rec := httptest.NewRecorder()
		mw(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, testAPIPath, nil))
		return rec.Header().Get("X-Request-ID")
	}

	if got := id(RequestID(withCustomID)); got != custom {
		t.Errorf("customized request ID = %q, want %q", got, custom)
	}
	if got := id(RequestID()); got == custom {
		t.Error("options for one middleware changed the default")
	}
}
