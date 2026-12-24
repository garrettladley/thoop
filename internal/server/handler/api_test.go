package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/service/auth"
	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xcontext"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/oauth2"
)

type fakeAuth struct{ auth.Service }

func (fakeAuth) RefreshToken(_ context.Context, req auth.RefreshRequest) (*auth.RefreshResult, error) {
	switch req.RefreshToken {
	case "":
		return nil, auth.ErrInvalidRefreshToken
	case "rejected":
		return nil, auth.ErrRefreshFailed
	case "broken":
		return nil, errors.New("boom")
	}
	token := &oauth2.Token{AccessToken: "access", TokenType: "bearer", Expiry: time.Now().Add(time.Hour + 500*time.Millisecond)}
	if req.RefreshToken == "rotated" {
		token.RefreshToken = "next"
	}
	return &auth.RefreshResult{Token: token}, nil
}

type fakeNotifications struct{ notification.Service }

func (fakeNotifications) GetUnacked(_ context.Context, _ int64, cursor int64, limit int32) (*notification.PollResult, error) {
	if cursor == 500 {
		return nil, errors.New("boom")
	}
	if cursor > 0 {
		return &notification.PollResult{}, nil
	}
	return &notification.PollResult{Notifications: []storage.Notification{{
		ID:         int64(limit),
		TraceID:    "t1",
		EntityType: storage.EntityTypeSleep,
		EntityID:   "e1",
		Action:     storage.ActionUpdated,
		Timestamp:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}}}, nil
}

func (fakeNotifications) Acknowledge(_ context.Context, _ int64, traceIDs []string) error {
	if traceIDs[0] == "broken" {
		return errors.New("boom")
	}
	return nil
}

// TestAPIWireFormat pins the responses that already-installed clients rely on.
func TestAPIWireFormat(t *testing.T) {
	t.Parallel()

	const (
		jsonType = "application/json"
		textType = "text/plain"
		list     = "/api/notifications"
		ack      = "/api/notifications/ack"
		refresh  = "/auth/refresh"
		badLimit = `{"message":"invalid limit parameter (must be 1-1000)"}`
	)

	tests := []struct {
		name        string
		method      string
		target      string
		body        string
		anonymous   bool
		status      int
		contentType string
		want        string
	}{
		{name: "list uses default limit", method: http.MethodGet, target: list, status: http.StatusOK, contentType: jsonType, want: `{"notifications":[{"id":100,"trace_id":"t1","entity_type":"sleep","entity_id":"e1","action":"updated","timestamp":"2026-01-02T03:04:05Z"}]}`},
		{name: "list empty page is an array", method: http.MethodGet, target: list + "?cursor=7&limit=1000", status: http.StatusOK, contentType: jsonType, want: `{"notifications":[]}`},
		{name: "list negative cursor", method: http.MethodGet, target: list + "?cursor=-1", status: http.StatusBadRequest, contentType: jsonType, want: `{"message":"invalid cursor parameter (expected non-negative integer)"}`},
		{name: "list malformed cursor", method: http.MethodGet, target: list + "?cursor=x", status: http.StatusBadRequest, contentType: jsonType, want: `{"message":"invalid cursor parameter (expected non-negative integer)"}`},
		{name: "list zero limit", method: http.MethodGet, target: list + "?limit=0", status: http.StatusBadRequest, contentType: jsonType, want: badLimit},
		{name: "list large limit", method: http.MethodGet, target: list + "?limit=1001", status: http.StatusBadRequest, contentType: jsonType, want: badLimit},
		{name: "list malformed limit", method: http.MethodGet, target: list + "?limit=x", status: http.StatusBadRequest, contentType: jsonType, want: badLimit},
		{name: "list without user", method: http.MethodGet, target: list, anonymous: true, status: http.StatusUnauthorized, contentType: jsonType, want: `{"message":"missing user context"}`},
		{name: "list service error", method: http.MethodGet, target: list + "?cursor=500", status: http.StatusInternalServerError, contentType: jsonType, want: `{"message":"failed to fetch notifications"}`},
		{name: "list wrong method", method: http.MethodPost, target: list, status: http.StatusMethodNotAllowed, contentType: textType, want: "Method Not Allowed"},

		{name: "ack", method: http.MethodPost, target: ack, body: `{"trace_ids":["t1"]}`, status: http.StatusOK, contentType: jsonType, want: `{"status":"ok"}`},
		{name: "ack empty", method: http.MethodPost, target: ack, body: `{"trace_ids":[]}`, status: http.StatusUnprocessableEntity, contentType: jsonType, want: `{"message":"unprocessable entity","fields":{"trace_ids":"array cannot be empty"}}`},
		{name: "ack malformed", method: http.MethodPost, target: ack, body: `{`, status: http.StatusBadRequest, contentType: jsonType, want: `{"message":"invalid JSON body"}`},
		{name: "ack without user", method: http.MethodPost, target: ack, body: `{"trace_ids":["t1"]}`, anonymous: true, status: http.StatusUnauthorized, contentType: jsonType, want: `{"message":"missing user context"}`},
		{name: "ack service error", method: http.MethodPost, target: ack, body: `{"trace_ids":["broken"]}`, status: http.StatusInternalServerError, contentType: jsonType, want: `{"message":"failed to acknowledge notifications"}`},

		{name: "refresh rotated", method: http.MethodPost, target: refresh, body: `{"refresh_token":"rotated"}`, status: http.StatusOK, contentType: jsonType, want: `{"access_token":"access","expires_in":3600,"refresh_token":"next","token_type":"bearer"}`},
		{name: "refresh not rotated", method: http.MethodPost, target: refresh, body: `{"refresh_token":"same"}`, status: http.StatusOK, contentType: jsonType, want: `{"access_token":"access","expires_in":3600,"token_type":"bearer"}`},
		{name: "refresh missing token", method: http.MethodPost, target: refresh, body: `{}`, status: http.StatusBadRequest, contentType: textType, want: "invalid or missing refresh token"},
		{name: "refresh malformed", method: http.MethodPost, target: refresh, body: `{`, status: http.StatusBadRequest, contentType: textType, want: "invalid request body"},
		{name: "refresh rejected", method: http.MethodPost, target: refresh, body: `{"refresh_token":"rejected"}`, status: http.StatusUnauthorized, contentType: textType, want: "token refresh failed"},
		{name: "refresh service error", method: http.MethodPost, target: refresh, body: `{"refresh_token":"broken"}`, status: http.StatusInternalServerError, contentType: textType, want: "internal server error"},
	}

	h := NewAPI(NewAuth(fakeAuth{}), NewNotifications(fakeNotifications{}))

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			if !tt.anonymous {
				ctx = xcontext.SetWhoopUserID(ctx, 1)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, tt.method, tt.target, strings.NewReader(tt.body)))

			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.contentType) {
				t.Errorf("content type = %q, want %q", got, tt.contentType)
			}
			got := strings.TrimSpace(rec.Body.String())
			if tt.contentType == jsonType {
				assertJSONEqual(t, got, tt.want)
			} else if got != tt.want {
				t.Errorf("body = %q, want %q", got, tt.want)
			}
		})
	}
}

func assertJSONEqual(t *testing.T, got, want string) {
	t.Helper()

	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("body %q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want %q is not JSON: %v", want, err)
	}
	if diff := cmp.Diff(w, g); diff != "" {
		t.Errorf("body mismatch (-want +got):\n%s", diff)
	}
}
