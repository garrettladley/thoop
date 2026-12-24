package sqlite

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	litesqlc "github.com/garrettladley/thoop/internal/sqlite/sqlc"
)

// TestConcurrentWriters covers the TUI and MCP server writing to one database file.
func TestConcurrentWriters(t *testing.T) {
	t.Parallel()

	cfg := DefaultConfig(filepath.Join(t.TempDir(), "test.db"))
	const writers, writes = 4, 25

	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			db, err := New(t.Context(), cfg)
			if err != nil {
				t.Errorf("New() error = %v", err)
				return
			}
			defer func() { _ = db.Close() }()

			for i := range writes {
				params := litesqlc.UpsertCycleParams{ID: int64(w*writes + i), Start: time.Unix(0, 0).UTC()}
				if err := db.UpsertCycle(t.Context(), params); err != nil {
					t.Errorf("UpsertCycle() error = %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
}
