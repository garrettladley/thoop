package sse

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/garrettladley/thoop/internal/api"
	"github.com/garrettladley/thoop/internal/storage"
	"github.com/garrettladley/thoop/internal/xhttp"
	"golang.org/x/oauth2"
)

type PollClient struct {
	api       *api.ClientWithResponses
	transport *pollTransport
}

func NewPollClient(baseURL string, tokenSource oauth2.TokenSource, sessionID string, apiKey string) *PollClient {
	transport := &pollTransport{
		base:        xhttp.NewTransport(),
		tokenSource: tokenSource,
		sessionID:   sessionID,
	}
	transport.apiKey.Store(&apiKey)
	retryTransport := xhttp.NewRetryTransport(transport, xhttp.DefaultRetryConfig())
	return &PollClient{
		api:       api.New(baseURL, &http.Client{Transport: retryTransport, Timeout: 30 * time.Second}),
		transport: transport,
	}
}

const defaultPollLimit = 100

// Poll fetches unacknowledged notifications using cursor-based pagination.
// Pass cursor=0 for the first page. Returns notifications with id > cursor.
func (c *PollClient) Poll(ctx context.Context, cursor int64, limit int32) ([]storage.Notification, error) {
	var params api.ListNotificationsParams
	if cursor > 0 {
		params.Cursor = &cursor
	}
	if limit > 0 {
		params.Limit = &limit
	}

	resp, err := c.api.ListNotificationsWithResponse(ctx, &params)
	if err != nil {
		return nil, fmt.Errorf("listing notifications: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, fmt.Errorf("unexpected status: %d", resp.StatusCode())
	}

	notifications := make([]storage.Notification, 0, len(resp.JSON200.Notifications))
	for _, n := range resp.JSON200.Notifications {
		notifications = append(notifications, storage.Notification{
			ID:         n.ID,
			TraceID:    n.TraceID,
			EntityType: storage.EntityType(n.EntityType),
			EntityID:   n.EntityID,
			Action:     storage.Action(n.Action),
			Timestamp:  n.Timestamp,
		})
	}

	return notifications, nil
}

func (c *PollClient) Ack(ctx context.Context, traceIDs []string) error {
	if len(traceIDs) == 0 {
		return nil
	}

	resp, err := c.api.AckNotificationsWithResponse(ctx, api.AckNotificationsRequest{TraceIds: traceIDs})
	if err != nil {
		return fmt.Errorf("acknowledging notifications: %w", err)
	}
	if resp.StatusCode() != http.StatusOK {
		return fmt.Errorf("unexpected status: %d", resp.StatusCode())
	}

	return nil
}

// PollAll fetches all unacknowledged notifications by paginating until exhausted.
// Sends notifications to the provided channel as they are fetched.
// Returns total count fetched, or error. Closes channel when done or on error.
func (c *PollClient) PollAll(ctx context.Context, ch chan<- storage.Notification) (int, error) {
	defer close(ch)

	var (
		cursor int64
		total  int
	)
	for {
		notifications, err := c.Poll(ctx, cursor, defaultPollLimit)
		if err != nil {
			return total, err
		}

		for _, n := range notifications {
			select {
			case ch <- n:
				total++
			case <-ctx.Done():
				return total, fmt.Errorf("context cancelled: %w", ctx.Err())
			}
		}

		if len(notifications) < defaultPollLimit {
			break
		}

		cursor = notifications[len(notifications)-1].ID
	}

	return total, nil
}

type pollTransport struct {
	base        http.RoundTripper
	tokenSource oauth2.TokenSource
	sessionID   string
	apiKey      atomic.Pointer[string] // replaced by SetAPIKey while requests are in flight
}

var _ http.RoundTripper = (*pollTransport)(nil)

func (t *pollTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token, err := t.tokenSource.Token()
	if err != nil {
		return nil, fmt.Errorf("getting token: %w", err)
	}

	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/json")

	if t.sessionID != "" {
		xhttp.SetRequestHeaderSessionID(req, t.sessionID)
	}
	if apiKey := t.apiKey.Load(); apiKey != nil && *apiKey != "" {
		xhttp.SetRequestHeaderAPIKey(req, *apiKey)
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("round trip: %w", err)
	}
	return resp, nil
}

func (c *PollClient) SetAPIKey(apiKey string) {
	c.transport.apiKey.Store(&apiKey)
}
