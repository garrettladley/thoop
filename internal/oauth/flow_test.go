package oauth

import (
	"io"
	"net/http"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestCallbackServerDoesNotBlockOnRepeatedCallbacks(t *testing.T) {
	t.Parallel()

	handler := func(http.ResponseWriter, *http.Request) (*oauth2.Token, string, error) {
		return &oauth2.Token{AccessToken: "a"}, "", nil
	}
	resultCh := make(chan tokenResult, 1)
	server, port, err := startCallbackServer(t.Context(), handler, resultCh)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()

	client := &http.Client{Timeout: 5 * time.Second}
	for i := range 3 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+port+callbackPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("callback %d: %v", i, err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("callback %d: %v", i, err)
		}
	}

	if result := <-resultCh; result.err != nil || result.token.AccessToken != "a" {
		t.Errorf("unexpected result: %+v", result)
	}
}

// Any web page can send the browser to the local callback, so only responses to this
// login may be accepted, and others must not end it.
func TestServerCallbackRequiresLoginState(t *testing.T) {
	t.Parallel()

	resultCh := make(chan tokenResult, 1)
	server, port, err := startCallbackServer(t.Context(), serverCallbackHandler("nonce"), resultCh)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()

	for _, tt := range []struct {
		query string
		want  int
	}{
		{query: "access_token=attacker", want: http.StatusBadRequest},
		{query: "access_token=attacker&client_state=guess", want: http.StatusBadRequest},
		{query: "error=access_denied", want: http.StatusBadRequest},
		{query: "access_token=mine&client_state=nonce", want: http.StatusOK},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+port+callbackPath+"?"+tt.query, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tt.want {
			t.Errorf("%s: status = %d, want %d", tt.query, resp.StatusCode, tt.want)
		}
	}

	if result := <-resultCh; result.err != nil || result.token.AccessToken != "mine" {
		t.Errorf("unexpected result: %+v", result)
	}
}
