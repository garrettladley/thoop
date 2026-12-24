package oauth

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/garrettladley/thoop/internal/keyring"
	"github.com/garrettladley/thoop/internal/sqlite"
)

func TestRefreshViaProxy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		status      int
		body        string
		wantRefresh string
		wantErr     string
	}{
		{name: "rotated", status: http.StatusOK, body: `{"access_token":"a","token_type":"bearer","expires_in":3600,"refresh_token":"next"}`, wantRefresh: "next"},
		{name: "not rotated", status: http.StatusOK, body: `{"access_token":"a","token_type":"bearer","expires_in":3600}`},
		{name: "rejected", status: http.StatusUnauthorized, wantErr: "refresh failed with status 401"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if got := r.Method + " " + r.URL.Path + " " + string(body); got != `POST /auth/refresh {"refresh_token":"old"}` {
					t.Errorf("request = %s", got)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			token, err := NewProxyTokenSource(srv.URL, nil, nil).refreshViaProxy(t.Context(), "old")
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if token.AccessToken != "a" || token.TokenType != "bearer" || token.RefreshToken != tt.wantRefresh {
				t.Errorf("unexpected token: %+v", token)
			}
			if left := time.Until(token.Expiry); left < 59*time.Minute || left > time.Hour {
				t.Errorf("expires in %s, want about an hour", left)
			}
		})
	}
}

func TestRefreshIfNeeded(t *testing.T) {
	t.Parallel()

	const storedValue = "stored"

	tests := []struct {
		name          string
		expiresIn     time.Duration
		refresh       string
		body          string
		wantRefreshed bool
		wantRefresh   string
	}{
		{name: "outside threshold", expiresIn: time.Hour, refresh: storedValue, wantRefresh: storedValue},
		{
			name: "valid but within threshold", expiresIn: 10 * time.Minute, refresh: storedValue,
			body:          `{"access_token":"new","token_type":"bearer","expires_in":3600,"refresh_token":"next"}`,
			wantRefreshed: true, wantRefresh: "next",
		},
		{
			name: "refresh token not rotated", expiresIn: 10 * time.Minute, refresh: storedValue,
			body:          `{"access_token":"new","token_type":"bearer","expires_in":3600}`,
			wantRefreshed: true, wantRefresh: storedValue,
		},
		{name: "valid without refresh token", expiresIn: 10 * time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.body == "" {
					t.Error("unexpected refresh")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			db, kr := newStores(t)
			source := NewProxyTokenSource(srv.URL, db, kr)
			stored := &oauth2.Token{AccessToken: storedValue, RefreshToken: tt.refresh, Expiry: time.Now().Add(tt.expiresIn)}
			if err := source.saveCredentials(t.Context(), stored); err != nil {
				t.Fatal(err)
			}

			refreshed, err := source.RefreshIfNeeded(t.Context(), 15*time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if (refreshed != nil) != tt.wantRefreshed {
				t.Errorf("refreshed = %v, want %t", refreshed, tt.wantRefreshed)
			}

			token, err := source.Token()
			if err != nil {
				t.Fatal(err)
			}
			wantAccess := storedValue
			if tt.wantRefreshed {
				wantAccess = "new"
			}
			if token.AccessToken != wantAccess || token.RefreshToken != tt.wantRefresh {
				t.Errorf("token = %s/%s, want %s/%s", token.AccessToken, token.RefreshToken, wantAccess, tt.wantRefresh)
			}
		})
	}
}

// Two processes, such as the TUI and the MCP server, share the stored credentials.
func TestTokenFollowsStoredCredentials(t *testing.T) {
	t.Parallel()

	db, kr := newStores(t)
	source := NewProxyTokenSource("http://unused.invalid", db, kr)
	other := NewProxyTokenSource("http://unused.invalid", db, kr)

	for i, access := range []string{"first", "second"} {
		token := &oauth2.Token{AccessToken: access, Expiry: time.Now().Add(time.Duration(i+1) * time.Hour)}
		if err := other.saveCredentials(t.Context(), token); err != nil {
			t.Fatal(err)
		}
		got, err := source.Token()
		if err != nil {
			t.Fatal(err)
		}
		if got.AccessToken != access {
			t.Errorf("access token = %s, want %s", got.AccessToken, access)
		}
	}

	if err := db.DeleteTokenMetadata(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Token(); !errors.Is(err, ErrNoToken) {
		t.Errorf("err after logout = %v, want %v", err, ErrNoToken)
	}
}

func newStores(t *testing.T) (sqlite.DB, *memoryKeyring) {
	t.Helper()

	db, err := sqlite.New(t.Context(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "thoop.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, &memoryKeyring{}
}

type memoryKeyring struct {
	keyring.Store

	values sync.Map
	setErr error
}

func (k *memoryKeyring) Set(key, value string) error {
	if k.setErr != nil {
		return k.setErr
	}
	k.values.Store(key, value)
	return nil
}

func (k *memoryKeyring) Get(key string) (string, error) {
	value, ok := k.values.Load(key)
	if !ok {
		return "", keyring.ErrNotFound
	}
	return value.(string), nil
}

// The refresh revokes the stored token, so losing the new one would sign the user out.
func TestRefreshedTokenSurvivesFailedSave(t *testing.T) {
	t.Parallel()

	for _, loggedInAgain := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"new","token_type":"bearer","expires_in":3600,"refresh_token":"next"}`)
		}))
		t.Cleanup(srv.Close)

		db, kr := newStores(t)
		source := NewProxyTokenSource(srv.URL, db, kr)
		// SQLite cannot read back a time in this zone
		expiry := time.Now().Add(10 * time.Minute).In(time.FixedZone("+0545", 5*3600+45*60))
		if err := source.saveCredentials(t.Context(), &oauth2.Token{AccessToken: "old", RefreshToken: "spent", Expiry: expiry}); err != nil {
			t.Fatal(err)
		}

		kr.setErr = errors.New("keyring locked")
		if _, err := source.RefreshIfNeeded(t.Context(), 15*time.Minute); !errors.Is(err, kr.setErr) {
			t.Fatalf("err = %v, want %v", err, kr.setErr)
		}
		kr.setErr = nil

		want := "new"
		if loggedInAgain {
			want = "login"
			login := &oauth2.Token{AccessToken: want, Expiry: time.Now().Add(time.Hour)}
			if err := NewProxyTokenSource(srv.URL, db, kr).saveCredentials(t.Context(), login); err != nil {
				t.Fatal(err)
			}
		}
		token, err := source.Token()
		if err != nil {
			t.Fatal(err)
		}
		if stored, _ := kr.Get(keyring.KeyAccessToken); token.AccessToken != want || stored != want {
			t.Errorf("token = %s, stored = %s, want %s", token.AccessToken, stored, want)
		}
	}
}
