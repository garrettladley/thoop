package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestApplyRecoversFromInterruptedMigration(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// make the last migration fail after its first statement
	setup := []string{
		`CREATE TABLE migrations_history (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, applied_at DATETIME)`,
		`INSERT INTO migrations_history (name) VALUES
			('000001_create_tokens.sql'), ('000002_create_whoop_data.sql'),
			('000003_add_notification_poll.sql'), ('000004_add_api_key.sql')`,
	}
	for _, stmt := range setup {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatalf("setup error = %v", err)
		}
	}
	if err := Apply(t.Context(), db); err == nil {
		t.Fatal("Apply() without a tokens table succeeded, want error")
	}

	if _, err := db.ExecContext(t.Context(), `CREATE TABLE tokens (id INTEGER, token_type TEXT, expiry DATETIME)`); err != nil {
		t.Fatalf("create tokens error = %v", err)
	}
	if err := Apply(t.Context(), db); err != nil {
		t.Fatalf("Apply() after interruption error = %v", err)
	}
	if err := Apply(t.Context(), db); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
}
