package whoop

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseAPIErrorRetryAfter(t *testing.T) {
	t.Parallel()

	const (
		message = "slow down"
		status  = "429 Too Many Requests"
	)

	tests := []struct {
		name       string
		retryAfter string
		body       string
		wantMsg    string
		want       time.Duration
	}{
		{"json body", "30", `{"message":"slow down"}`, message, 30 * time.Second},
		{"proxy nanoseconds", "30", `{"message":"slow down","retry_after":60000000000}`, message, time.Minute},
		{"plain text body", "30", message, message, 30 * time.Second},
		{"empty body", "30", "", status, 30 * time.Second},
		{"http date", time.Now().Add(2 * time.Hour).UTC().Format(http.TimeFormat), "{}", status, 2 * time.Hour},
		{"below minimum", "1", "{}", status, 5 * time.Second},
		{"missing", "", "{}", status, 5 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resp := &http.Response{
				Status:     status,
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}
			resp.Header.Set("Retry-After", tt.retryAfter)

			apiErr, ok := errors.AsType[*APIError](parseAPIError(resp))
			if !ok {
				t.Fatal("expected an APIError")
			}
			if apiErr.Message != tt.wantMsg {
				t.Errorf("message = %q, want %q", apiErr.Message, tt.wantMsg)
			}
			// http dates are relative to now and have second precision
			if diff := tt.want - apiErr.RetryAfter; diff < 0 || diff > 2*time.Second {
				t.Errorf("retry after = %v, want %v", apiErr.RetryAfter, tt.want)
			}
		})
	}
}
