package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/garrettladley/thoop"
	"github.com/garrettladley/thoop/internal/oauth"
	"github.com/garrettladley/thoop/internal/service/auth"
	"github.com/garrettladley/thoop/internal/storage"
)

type memoryStates map[string]storage.StateEntry

func (m memoryStates) Set(_ context.Context, state string, entry storage.StateEntry, _ time.Duration) error {
	m[state] = entry
	return nil
}

func (m memoryStates) GetAndDelete(_ context.Context, state string) (storage.StateEntry, error) {
	entry, ok := m[state]
	if !ok {
		return storage.StateEntry{}, storage.ErrNotFound
	}
	delete(m, state)
	return entry, nil
}

// get returns the URL that handler redirects a GET of target to.
func get(t *testing.T, handler http.HandlerFunc, target string) (int, *url.URL) {
	t.Helper()

	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return rec.Code, location
}

func TestAuthReturnsClientState(t *testing.T) {
	t.Parallel()

	const nonce = "a+b/c=="
	config := &oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://whoop.invalid/auth"}}

	for _, tt := range []struct{ name, param, want string }{
		{name: "sent", param: "&client_state=" + url.QueryEscape(nonce), want: nonce},
		{name: "older client"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := NewAuth(auth.NewOAuth(config, memoryStates{}, nil, nil))
			assertState := func(callback *url.URL) {
				t.Helper()
				if got := callback.Query()[oauth.ParamClientState]; callback.Host != "localhost:1234" || strings.Join(got, ",") != tt.want {
					t.Errorf("callback = %s, want client state %q", callback, tt.want)
				}
			}

			_, incompatible := get(t, h.HandleAuthStart, "/auth/start?local_port=1234"+tt.param)
			assertState(incompatible)

			_, authorize := get(t, h.HandleAuthStart, "/auth/start?local_port=1234&client_version="+thoop.Version+tt.param)
			_, denied := get(t, h.HandleAuthCallback, "/auth/callback?error=access_denied&state="+url.QueryEscape(authorize.Query().Get("state")))
			assertState(denied)
		})
	}

	h := NewAuth(auth.NewOAuth(config, memoryStates{}, nil, nil))
	if code, _ := get(t, h.HandleAuthStart, "/auth/start?local_port=1234&client_state="+strings.Repeat("a", 129)); code != http.StatusBadRequest {
		t.Errorf("status for an oversized client state = %d, want %d", code, http.StatusBadRequest)
	}

	rec := httptest.NewRecorder()
	redirectWithToken(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), "1234", nonce, &oauth2.Token{}, "key")
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || location.Query().Get(oauth.ParamClientState) != nonce {
		t.Errorf("token callback = %s, %v, want client state %q", location, err, nonce)
	}
}
