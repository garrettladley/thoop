package main

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"

	"github.com/garrettladley/thoop"
	"github.com/garrettladley/thoop/internal/client/github"
	"github.com/garrettladley/thoop/internal/version"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "thoop",
		Short: "WHOOP data in your terminal",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := updateVersionIfNecessary(cmd.Context(), github.NewClient()); err != nil {
				return err
			}
			return runTUI(cmd, args)
		},
	}

	rootCmd.AddCommand(upgradeCmd())
	rootCmd.AddCommand(logoutCmd())
	rootCmd.AddCommand(purgeCmd())
	rootCmd.AddCommand(mcpCmd())
	addDevCommands(rootCmd)

	if err := fang.Execute(context.Background(), rootCmd,
		fang.WithVersion(thoop.Version),
		fang.WithColorSchemeFunc(fang.AnsiColorScheme),
		fang.WithNotifySignal(os.Interrupt, syscall.SIGTERM),
	); err != nil {
		os.Exit(1)
	}
}

// updateCheckTimeout bounds how long a slow network can delay startup.
const updateCheckTimeout = 3 * time.Second

func updateVersionIfNecessary(ctx context.Context, client *github.Client) error {
	checkCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	latest, err := client.GetLatestThoopRelease(checkCtx)
	if ctx.Err() != nil {
		return fmt.Errorf("checking for updates: %w", ctx.Err())
	}
	if err != nil {
		// thoop is local-first, so it must start without a network
		fmt.Fprintf(os.Stderr, "Skipping update check: %v\n", err)
		return nil
	}

	var (
		currentVersion = thoop.Version
		latestVersion  = latest.TagName
	)

	if !version.IsNewer(currentVersion, latestVersion) {
		return nil
	}

	verr := version.CheckCompatibilityBetween(currentVersion, latestVersion)
	if verr == nil {
		return nil
	}

	fmt.Printf("Update available: %s → %s\n", currentVersion, latestVersion)
	fmt.Print("Would you like to install it? [y/N]: ")

	if !confirm(ctx, os.Stdin) {
		fmt.Println("Exiting...")
		os.Exit(0)
		return nil
	}

	if err := upgrade(ctx, currentVersion, latest.TagName); err != nil {
		return err
	}

	fmt.Println("\nRun `thoop` again to use the new version.")
	os.Exit(0)
	return nil
}
