package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	gokeyring "github.com/zalando/go-keyring"

	"github.com/garrettladley/thoop/internal/paths"
)

// These tests replace process-wide state (HOME, stdio, the keyring), so they
// can't be parallel. Without a stored token no request is sent to WHOOP.

func TestPurgeAbortsOnCancelledPrompt(t *testing.T) { //nolint:paralleltest // see above
	dir := setupHome(t)
	gokeyring.MockInit()

	stdin, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() {
		_ = stdinWriter.Close()
		os.Stdin = original
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	done := make(chan error, 1)
	go func() { done <- runPurge(ctx, false) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("prompt ignored cancellation")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("data was deleted: %v", err)
	}
}

func TestPurgeReportsUnrevokedAccess(t *testing.T) { //nolint:paralleltest // see above
	dir := setupHome(t)
	gokeyring.MockInit()

	ctx, cancel := context.WithCancel(t.Context())
	cancel() // skips the client's retry backoff

	output := captureStdout(t, func() {
		if err := runPurge(ctx, true); err != nil {
			t.Error(err)
		}
	})
	if strings.Contains(output, "and WHOOP access revoked") || !strings.Contains(output, "not revoked") {
		t.Errorf("output = %q", output)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("data was not deleted: %v", err)
	}
}

func TestCleanupReportsKeyringFailure(t *testing.T) { //nolint:paralleltest // see above
	errKeyring := errors.New("keyring is locked")

	for name, run := range map[string]func(context.Context) error{ //nolint:paralleltest // see above
		"logout": runLogout,
		"purge":  func(ctx context.Context) error { return runPurge(ctx, true) },
	} {
		t.Run(name, func(t *testing.T) {
			setupHome(t)
			gokeyring.MockInitWithError(errKeyring)
			t.Cleanup(gokeyring.MockInit)

			if err := run(t.Context()); err == nil || !strings.Contains(err.Error(), errKeyring.Error()) {
				t.Errorf("err = %v, want %v", err, errKeyring)
			}
		})
	}
}

func setupHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir, err := paths.EnsureDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, home) {
		t.Fatalf("directory %s is outside the test home", dir)
	}
	return dir
}

func captureStdout(t *testing.T, run func()) string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	defer func() { os.Stdout = original }()

	run()
	_ = writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}
