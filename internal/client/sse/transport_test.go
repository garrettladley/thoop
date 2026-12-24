package sse

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/garrettladley/thoop/internal/api"
	go_json "github.com/goccy/go-json"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/oauth2"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTransportsLeaveRequestUnmodified(t *testing.T) {
	t.Parallel()

	tokens := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	tests := []struct {
		name string
		new  func(base http.RoundTripper) http.RoundTripper
	}{
		{"poll", func(base http.RoundTripper) http.RoundTripper {
			return &pollTransport{base: base, tokenSource: tokens}
		}},
		{"sse", func(base http.RoundTripper) http.RoundTripper {
			return &sseTransport{base: base, tokenSource: tokens}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var sent http.Header
			transport := tt.new(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				sent = req.Header
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}))

			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()

			if got := sent.Get("Authorization"); got != "Bearer "+testAccessToken {
				t.Errorf("sent Authorization = %q, want %q", got, "Bearer "+testAccessToken)
			}
			if len(req.Header) != 0 {
				t.Errorf("caller's headers were modified: %v", req.Header)
			}
		})
	}
}

func TestAckRetriesWithBody(t *testing.T) {
	t.Parallel()

	want := []string{"a", "b"}
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := attempts.Add(1)
		var body api.AckNotificationsRequest
		if err := go_json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("attempt %d: decoding body: %v", count, err)
		}
		if diff := cmp.Diff(want, body.TraceIds); diff != "" {
			t.Errorf("attempt %d: trace IDs mismatch (-want +got):\n%s", count, diff)
		}
		if count == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	tokens := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	if err := NewPollClient(srv.URL, tokens, "session", "key").Ack(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
}
