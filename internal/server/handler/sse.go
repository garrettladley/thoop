package handler

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/garrettladley/thoop/internal/service/notification"
	"github.com/garrettladley/thoop/internal/xcontext"
	"github.com/garrettladley/thoop/internal/xslog"
	go_json "github.com/goccy/go-json"
)

const (
	sseHeartbeatInterval = 30 * time.Second
	sseWriteTimeout      = 45 * time.Second
	sseFieldTime         = "time"
)

type SSE struct {
	service notification.Service

	shutdown     chan struct{}
	shutdownOnce sync.Once
}

func NewSSE(service notification.Service) *SSE {
	return &SSE{service: service, shutdown: make(chan struct{})}
}

// Shutdown ends all streams. Register it with [http.Server.RegisterOnShutdown],
// since [http.Server.Shutdown] waits for active connections but does not interrupt them.
func (h *SSE) Shutdown() {
	h.shutdownOnce.Do(func() { close(h.shutdown) })
}

// HandleStream handles GET /api/notifications/stream requests.
func (h *SSE) HandleStream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	logger := xslog.FromContext(ctx)

	logger.DebugContext(ctx, "SSE HandleStream called")

	userID, ok := xcontext.GetWhoopUserID(ctx)
	if !ok {
		logger.WarnContext(ctx, "SSE: no user ID in context")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	logger.DebugContext(ctx, "SSE: got user ID", xslog.UserID(userID))

	flusher, ok := w.(http.Flusher)
	if !ok {
		logger.WarnContext(ctx, "SSE: flusher not supported")
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	logger.DebugContext(ctx, "SSE: subscribing to notifications")

	notifCh, unsubscribe, err := h.service.Subscribe(ctx, userID)
	if err != nil {
		logger.ErrorContext(ctx, "failed to subscribe to notifications",
			xslog.Error(err),
			xslog.UserID(userID),
		)
		http.Error(w, "failed to subscribe", http.StatusInternalServerError)
		return
	}
	defer unsubscribe()

	logger.InfoContext(ctx, "SSE connection established", xslog.UserID(userID))

	rc := http.NewResponseController(w)

	if err := writeSSEEvent(rc, w, flusher, "connected", map[string]any{
		"user_id":    userID,
		sseFieldTime: time.Now().Format(time.RFC3339),
	}); err != nil {
		logger.ErrorContext(ctx, "failed to send connected event", xslog.Error(err))
		return
	}

	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-h.shutdown:
			logger.InfoContext(ctx, "SSE graceful shutdown initiated", xslog.UserID(userID))

			// best effort: send shutdown event to client
			_ = writeSSEEvent(rc, w, flusher, "shutdown", map[string]string{
				"reason":     "server-restart",
				sseFieldTime: time.Now().Format(time.RFC3339),
			})

			return

		case <-ctx.Done():
			logger.InfoContext(ctx, "SSE connection closed by client", xslog.UserID(userID))
			return

		case n, ok := <-notifCh:
			if !ok {
				logger.InfoContext(ctx, "notification channel closed", xslog.UserID(userID))
				return
			}

			if err := writeSSEEvent(rc, w, flusher, "notification", n); err != nil {
				logger.ErrorContext(ctx, "failed to send notification event", xslog.Error(err))
				return
			}

		case t := <-heartbeat.C:
			if err := writeSSEEvent(rc, w, flusher, "heartbeat", map[string]string{
				sseFieldTime: t.Format(time.RFC3339),
			}); err != nil {
				logger.ErrorContext(ctx, "failed to send heartbeat", xslog.Error(err))
				return
			}
		}
	}
}

func writeSSEEvent(rc *http.ResponseController, w http.ResponseWriter, flusher http.Flusher, event string, data any) error {
	// extend write deadline before each write (ignore if not supported)
	if err := rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("failed to set write deadline: %w", err)
	}

	jsonData, err := go_json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal event data: %w", err)
	}

	if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
		return fmt.Errorf("failed to write event: %w", err)
	}

	if _, err := fmt.Fprintf(w, "data: %s\n\n", jsonData); err != nil {
		return fmt.Errorf("failed to write data: %w", err)
	}

	flusher.Flush()
	return nil
}
