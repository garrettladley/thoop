package oauth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
