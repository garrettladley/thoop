package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestChainReusesMiddleware(t *testing.T) {
	t.Parallel()

	var calls []string
	record := func(name string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	shared := []func(http.Handler) http.Handler{record("first"), record("second")}

	for range 2 {
		calls = nil
		h := Chain(http.NotFoundHandler(), shared...)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, testAPIPath, nil))
		if diff := cmp.Diff([]string{"first", "second"}, calls); diff != "" {
			t.Errorf("call order mismatch (-want +got):\n%s", diff)
		}
	}
}
