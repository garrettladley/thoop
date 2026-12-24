package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/garrettladley/thoop/internal/client/github"
)

func TestUpdateCheckFailureDoesNotPreventStartup(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden) // rate limited
	}))
	client := github.NewClient(github.WithBaseURL(server.URL))
	if err := updateVersionIfNecessary(t.Context(), client); err != nil {
		t.Errorf("rate limited: err = %v, want nil", err)
	}

	server.Close()
	if err := updateVersionIfNecessary(t.Context(), client); err != nil {
		t.Errorf("offline: err = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := updateVersionIfNecessary(ctx, client); !errors.Is(err, context.Canceled) {
		t.Errorf("interrupted: err = %v, want %v", err, context.Canceled)
	}
}
