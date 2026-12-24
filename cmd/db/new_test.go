package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewMigration(t *testing.T) {
	// the directories must exist in the repository
	for _, dir := range migrationDirs {
		if _, err := os.Stat(filepath.Join("..", "..", dir)); err != nil {
			t.Error(err)
		}
	}

	const name = "add_x"
	t.Chdir(t.TempDir())
	for _, dir := range migrationDirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "000007_existing.sql"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{args: []string{name}, want: "internal/migrations/sqlite/sql/000008_add_x.sql"},
		{args: []string{name, "--db", "postgres"}, want: "internal/migrations/postgres/sql/000008_add_x.sql"},
	} {
		cmd := newMigrationCmd()
		cmd.SetArgs(tt.args)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("new %v: %v", tt.args, err)
		}
		if _, err := os.Stat(tt.want); err != nil {
			t.Errorf("new %v: %v", tt.args, err)
		}
	}

	cmd := newMigrationCmd()
	cmd.SetArgs([]string{name, "--db", "mysql"})
	if err := cmd.ExecuteContext(t.Context()); err == nil {
		t.Error("expected an error for an unknown database")
	}
}
