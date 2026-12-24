package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xcontext"
)

type idleNotifications struct{ notification.Service }

func (idleNotifications) Subscribe(context.Context, int64) (<-chan storage.Notification, func(), error) {
	return nil, func() {}, nil
}

func TestHandleStream_Shutdown(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h := NewSSE(idleNotifications{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(xcontext.SetWhoopUserID(t.Context(), 1), http.MethodGet, "/api/notifications/stream", nil)

		done := make(chan struct{})
		go func() {
			defer close(done)
			h.HandleStream(rec, req)
		}()

		synctest.Wait()
		h.Shutdown()
		<-done

		if body := rec.Body.String(); !strings.Contains(body, "event: shutdown\n") {
			t.Errorf("expected a shutdown event, got %q", body)
		}
	})
}
