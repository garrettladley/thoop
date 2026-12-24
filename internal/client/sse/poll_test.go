package sse

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/server/handler"
	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xcontext"
	"github.com/garrettladley/thoop/internal/xhttp"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/oauth2"
)

const testAccessToken = "access"

type fakeStore struct {
	storage.NotificationStore
	pending []storage.Notification
	acked   []string
}

func (s *fakeStore) GetUnacked(_ context.Context, _ int64, cursor int64, limit int32) ([]storage.Notification, error) {
	var page []storage.Notification
	for _, n := range s.pending {
		if n.ID > cursor && len(page) < int(limit) {
			page = append(page, n)
		}
	}
	return page, nil
}

func (s *fakeStore) Acknowledge(_ context.Context, _ int64, traceIDs []string) error {
	s.acked = append(s.acked, traceIDs...)
	return nil
}

// newTestClient connects a PollClient to the real API handler.
func newTestClient(t *testing.T, store *fakeStore) *PollClient {
	t.Helper()

	h := handler.NewAPI(handler.NewAuth(nil), handler.NewNotifications(notification.NewStore(store)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testAccessToken ||
			xhttp.GetRequestHeaderAPIKey(r) != "key" ||
			xhttp.GetRequestHeaderSessionID(r) != "session" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r.WithContext(xcontext.SetWhoopUserID(r.Context(), 1)))
	}))
	t.Cleanup(srv.Close)

	tokens := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: testAccessToken})
	return NewPollClient(srv.URL, tokens, "session", "key")
}

func TestPollAllPaginates(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	for i := range int64(2*defaultPollLimit + 5) {
		store.pending = append(store.pending, storage.Notification{
			ID:         i + 1,
			TraceID:    "trace",
			EntityType: storage.EntityTypeRecovery,
			EntityID:   "entity",
			Action:     storage.ActionDeleted,
			Timestamp:  time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC),
		})
	}

	ch := make(chan storage.Notification, len(store.pending))
	total, err := newTestClient(t, store).PollAll(t.Context(), ch)
	if err != nil {
		t.Fatal(err)
	}
	if total != len(store.pending) {
		t.Errorf("total = %d, want %d", total, len(store.pending))
	}

	var got []storage.Notification
	for n := range ch {
		got = append(got, n)
	}
	if diff := cmp.Diff(store.pending, got); diff != "" {
		t.Errorf("notifications mismatch (-want +got):\n%s", diff)
	}
}

func TestAck(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	want := []string{"t1", "t2"}
	if err := newTestClient(t, store).Ack(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, store.acked); diff != "" {
		t.Errorf("acked mismatch (-want +got):\n%s", diff)
	}
}

func TestPollReportsStatus(t *testing.T) {
	t.Parallel()

	client := newTestClient(t, &fakeStore{})
	client.SetAPIKey("wrong")
	if _, err := client.Poll(t.Context(), 0, 0); err == nil || err.Error() != "unexpected status: 401" {
		t.Errorf("err = %v, want unexpected status: 401", err)
	}
}
