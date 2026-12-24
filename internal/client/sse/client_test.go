package sse

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/garrettladley/thoop/internal/storage"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/oauth2"
)

const (
	testEmptyPage    = `{"notifications":[]}`
	testNotification = `{"id":1,"trace_id":"t1","entity_type":"sleep","entity_id":"e1","action":"updated","timestamp":"2026-01-02T03:04:05Z"}`
)

func testResponse(status int, contentType string, body io.Reader) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(body),
	}
}

// newFakeClient returns a Client whose stream and poll requests are served in process.
func newFakeClient(stream, poll roundTripFunc) *Client {
	tokens := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	client := NewClient("http://example.com", tokens, "session", "key", slog.New(slog.DiscardHandler))
	client.transport.base = stream
	client.poller.transport.base = poll
	return client
}

func emptyPoll(*http.Request) (*http.Response, error) {
	return testResponse(http.StatusOK, "application/json", strings.NewReader(testEmptyPage)), nil
}

func TestConnectWaitsAfterCleanClose(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var attempts []time.Duration
		start := time.Now()
		client := newFakeClient(func(*http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Since(start))
			if len(attempts) == 3 {
				cancel()
			}
			return testResponse(http.StatusOK, "text/event-stream", http.NoBody), nil
		}, emptyPoll)

		if err := client.Connect(ctx, func(storage.Notification) {}); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if diff := cmp.Diff([]time.Duration{0, initialBackoff, 2 * initialBackoff}, attempts); diff != "" {
			t.Errorf("attempt times mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestConnectResetsBackoffAfterStreaming(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var attempts []time.Duration
		start := time.Now()
		client := newFakeClient(func(*http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Since(start))
			switch len(attempts) {
			case 4: // streams for an hour, then the connection drops
				body, w := io.Pipe()
				time.AfterFunc(time.Hour, func() { _ = w.CloseWithError(io.ErrUnexpectedEOF) })
				return testResponse(http.StatusOK, "text/event-stream", body), nil
			case 5:
				cancel()
			}
			return nil, errors.New("connection refused")
		}, emptyPoll)

		if err := client.Connect(ctx, func(storage.Notification) {}); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		want := []time.Duration{0, 1 * time.Second, 3 * time.Second, 7 * time.Second, time.Hour + 8*time.Second}
		if diff := cmp.Diff(want, attempts); diff != "" {
			t.Errorf("attempt times mismatch (-want +got):\n%s", diff)
		}
	})
}

// A notification published while the client is connecting reaches neither an
// earlier poll nor the subscription, so it must be polled for after subscribing.
func TestConnectDeliversNotificationPublishedWhileConnecting(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var streams int
	client := newFakeClient(func(*http.Request) (*http.Response, error) {
		streams++
		return testResponse(http.StatusOK, "text/event-stream", http.NoBody), nil
	}, func(*http.Request) (*http.Response, error) {
		page := testEmptyPage
		if streams > 0 {
			page = `{"notifications":[` + testNotification + `]}`
		}
		return testResponse(http.StatusOK, "application/json", strings.NewReader(page)), nil
	})

	_ = client.Connect(ctx, func(n storage.Notification) {
		if n.TraceID != "t1" {
			t.Errorf("trace ID = %q, want t1", n.TraceID)
		}
		cancel()
	})
	if streams != 1 {
		t.Errorf("notification delivered after %d connections, want 1", streams)
	}
}

func TestConnectOnceJoinsDataLines(t *testing.T) {
	t.Parallel()

	first, second, _ := strings.Cut(testNotification, ",")
	stream := "event: notification\ndata: " + first + ",\ndata: " + second + "\n\n"
	client := newFakeClient(func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, "text/event-stream", strings.NewReader(stream)), nil
	}, emptyPoll)

	var got []string
	if _, err := client.connectOnce(t.Context(), func(n storage.Notification) { got = append(got, n.TraceID) }); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"t1"}, got); diff != "" {
		t.Errorf("trace IDs mismatch (-want +got):\n%s", diff)
	}
}

// Run with -race: the poll result used to be read before it was written.
func TestCatchUpReportsPollError(t *testing.T) {
	t.Parallel()

	client := newFakeClient(nil, func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusUnauthorized, "application/json", strings.NewReader(`{"message":"no"}`)), nil
	})
	for range 100 {
		if err := client.catchUp(t.Context(), func(storage.Notification) {}); err == nil {
			t.Fatal("err = nil, want the poll error")
		}
	}
}

// Run with -race: the TUI replaces the key while the client is reconnecting.
func TestSetAPIKeyDuringRequests(t *testing.T) {
	t.Parallel()

	client := newFakeClient(func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, "text/event-stream", http.NoBody), nil
	}, emptyPoll)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = client.connectOnce(t.Context(), func(storage.Notification) {})
	}()
	client.SetAPIKey("new")
	<-done
}
