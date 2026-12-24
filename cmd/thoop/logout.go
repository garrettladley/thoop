package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/config"
	"github.com/garrettladley/thoop/internal/keyring"
	"github.com/garrettladley/thoop/internal/oauth"
	"github.com/garrettladley/thoop/internal/paths"
	"github.com/garrettladley/thoop/internal/repository"
	"github.com/garrettladley/thoop/internal/sqlite"
)

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Log out and clear all stored credentials and cached data",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogout(cmd.Context())
		},
	}
}

func runLogout(ctx context.Context) error {
	if _, err := paths.EnsureDir(); err != nil {
		return fmt.Errorf("failed to ensure directory: %w", err)
	}

	dbPath, err := paths.DB()
	if err != nil {
		return fmt.Errorf("failed to get database path: %w", err)
	}

	db, err := sqlite.New(ctx, sqlite.DefaultConfig(dbPath))
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer func() {
		_ = db.Close()
	}()

	kr := keyring.NewOSKeyring()

	tokenSource := oauth.NewProxyTokenSource(config.ServerURL, db, kr)

	// go directly to WHOOP, not through proxy
	client := whoop.New(tokenSource)
	_ = client.User.RevokeAccess(ctx) // best effort - token may already be invalid

	// delete from keyring, reporting a failure once the rest is cleaned up
	keyringErr := kr.DeleteAll()

	// delete token metadata from SQLite
	if err := db.DeleteTokenMetadata(ctx); err != nil {
		return fmt.Errorf("failed to delete token metadata: %w", err)
	}

	// the next login may be to another account
	if err := repository.Clear(ctx, db); err != nil {
		return fmt.Errorf("failed to delete cached data: %w", err)
	}

	if keyringErr != nil {
		return fmt.Errorf("failed to clear keyring: %w", keyringErr)
	}

	fmt.Println("Successfully logged out")
	return nil
}
