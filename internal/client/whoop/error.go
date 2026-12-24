package whoop

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/garrettladley/thoop/internal/xhttp"
	go_json "github.com/goccy/go-json"
)

type APIError struct {
	StatusCode int
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("whoop api: %d %s", e.StatusCode, e.Message)
}

func (e *APIError) IsRateLimited() bool {
	return e.StatusCode == http.StatusTooManyRequests
}

func parseAPIError(resp *http.Response) error {
	const minRetryAfter = 5 * time.Second

	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Message:    resp.Status,
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		apiErr.RetryAfter = max(xhttp.ParseRetryAfter(resp, 0), minRetryAfter)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return apiErr
	}

	var errResp struct {
		Message    string `json:"message"`
		Error      string `json:"error"`
		RetryAfter int64  `json:"retry_after"` // nanoseconds from proxy server
	}

	if err := go_json.Unmarshal(body, &errResp); err != nil {
		if len(body) > 0 {
			apiErr.Message = string(body)
		}
		return apiErr
	}

	if msg := cmp.Or(errResp.Message, errResp.Error); msg != "" {
		apiErr.Message = msg
	}
	if resp.StatusCode == http.StatusTooManyRequests && errResp.RetryAfter > 0 {
		apiErr.RetryAfter = time.Duration(errResp.RetryAfter)
	}

	return apiErr
}
