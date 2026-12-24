package whoop

import (
	"net/http"
	"testing"

	"golang.org/x/oauth2"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestWhoopTransportLeavesRequestUnmodified(t *testing.T) {
	t.Parallel()

	var sent http.Header
	transport := &whoopTransport{
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			sent = req.Header
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}),
		tokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "access"}),
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if got := sent.Get("Authorization"); got != "Bearer access" {
		t.Errorf("sent Authorization = %q, want %q", got, "Bearer access")
	}
	if len(req.Header) != 0 {
		t.Errorf("caller's headers were modified: %v", req.Header)
	}
}

// Run with -race: the TUI replaces the key while requests are in flight.
func TestSetAPIKeyDuringRequests(t *testing.T) {
	t.Parallel()

	client := New(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "access"}), WithProxyURL("http://example.com"), WithAPIKey("old"))
	client.transport.base = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.User.RevokeAccess(t.Context())
	}()
	client.SetAPIKey("new")
	<-done
}
