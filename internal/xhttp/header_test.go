package xhttp

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestSetHeaderRetryAfterRoundsUp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		retryAfter time.Duration
		want       string
	}{
		{500 * time.Millisecond, "1"},
		{time.Second, "1"},
		{59*time.Second + time.Millisecond, "60"},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		SetHeaderRetryAfter(rec, tt.retryAfter)
		if got := rec.Header().Get("Retry-After"); got != tt.want {
			t.Errorf("Retry-After for %v = %q, want %q", tt.retryAfter, got, tt.want)
		}
	}
}
