package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/storage"
)

type fakeStore struct {
	storage.NotificationStore
	err error
}

func (s fakeStore) Add(context.Context, int64, storage.Notification) error { return s.err }

// WHOOP only redelivers a webhook that was not acknowledged with a 2xx, so a
// notification that was not stored must not be reported as processed.
func TestProcessWebhook_ReportsStoreFailure(t *testing.T) {
	t.Parallel()

	const (
		secret = "secret"
		body   = `{"type":"sleep.updated","user_id":1,"id":"e1","trace_id":"t1"}`
	)
	errStore := errors.New("connection refused")

	for _, want := range []error{nil, errStore} {
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(timestamp + body))

		err := NewProcessor(secret, fakeStore{err: want}).ProcessWebhook(t.Context(), ProcessRequest{
			Body:      []byte(body),
			Signature: base64.StdEncoding.EncodeToString(mac.Sum(nil)),
			Timestamp: timestamp,
		})
		if !errors.Is(err, want) {
			t.Errorf("ProcessWebhook() = %v, want %v", err, want)
		}
	}
}
