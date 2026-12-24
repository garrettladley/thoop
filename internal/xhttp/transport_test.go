package xhttp

import (
	"net/http"
	"testing"

	"github.com/garrettladley/thoop/internal/version"
)

func TestThoopTransport_LeavesRequestUnmodified(t *testing.T) {
	t.Parallel()

	var sent http.Header
	transport := &thoopTransport{base: &mockTransport{
		roundTrip: func(req *http.Request) (*http.Response, error) {
			sent = req.Header
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		},
	}}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if sent.Get("User-Agent") == "" || sent.Get(version.Header) == "" {
		t.Errorf("expected thoop headers to be sent, got %v", sent)
	}
	if len(req.Header) != 0 {
		t.Errorf("expected the caller's headers to be left unmodified, got %v", req.Header)
	}
}
