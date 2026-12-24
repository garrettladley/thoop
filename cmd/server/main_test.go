package main

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func listen(t *testing.T) net.Listener {
	t.Helper()

	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listening: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func TestServe_ReturnsServerError(t *testing.T) {
	t.Parallel()

	listener := listen(t)
	_ = listener.Close()

	server := &http.Server{ReadHeaderTimeout: time.Second}
	result := make(chan error, 1)
	go func() { result <- serve(t.Context(), server, listener, nil, slog.New(slog.DiscardHandler)) }()

	select {
	case err := <-result:
		if err == nil {
			t.Error("expected an error for a closed listener")
		}
	case <-time.After(5 * time.Second):
		t.Error("serve did not return after the server failed")
	}
}

func TestServe_DrainsInFlightRequests(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	shuttingDown := make(chan struct{})
	server := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-shuttingDown
			if err := r.Context().Err(); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, "done")
		}),
	}
	server.RegisterOnShutdown(func() { close(shuttingDown) })

	listener := listen(t)
	stop := make(chan os.Signal, 1)
	result := make(chan error, 1)
	go func() { result <- serve(t.Context(), server, listener, stop, slog.New(slog.DiscardHandler)) }()
	go func() {
		<-started
		stop <- os.Interrupt
	}()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String(), nil)
	if err != nil {
		t.Fatalf("creating request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("in-flight request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "done" {
		t.Errorf("response = %q, %v, want %q", body, err, "done")
	}
	if err := <-result; err != nil {
		t.Errorf("serve() = %v, want nil", err)
	}
}

func TestGlobalMiddleware_LogsPanicsWithRequestID(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	h := withGlobalMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}), slog.New(slog.NewTextHandler(&logs, nil)))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	for _, msg := range []string{"panic recovered", "http request"} {
		var line string
		for l := range strings.Lines(logs.String()) {
			if strings.Contains(l, msg) {
				line = l
			}
		}
		if !strings.Contains(line, "request_id=") {
			t.Errorf("log line for %q = %q, want one with a request ID", msg, line)
		}
	}
}
