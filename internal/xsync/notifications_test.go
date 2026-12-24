package xsync

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/repository"
	"github.com/garrettladley/thoop/internal/sqlite"
	"github.com/garrettladley/thoop/internal/storage"
)

func TestProcessDeletesRecoveryAfterItsSleep(t *testing.T) {
	t.Parallel()

	db, err := sqlite.New(t.Context(), sqlite.DefaultConfig(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatalf("sqlite.New() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)

	const sleepID = "sleep-1"
	if err := repo.Sleeps.Upsert(t.Context(), &whoop.Sleep{ID: sleepID, CycleID: 1}); err != nil {
		t.Fatalf("Sleeps.Upsert() error = %v", err)
	}
	if err := repo.Recoveries.Upsert(t.Context(), &whoop.Recovery{CycleID: 1, SleepID: sleepID}); err != nil {
		t.Fatalf("Recoveries.Upsert() error = %v", err)
	}

	processor := NewNotificationProcessor(nil, repo, slog.New(slog.DiscardHandler))
	for _, entityType := range []storage.EntityType{storage.EntityTypeSleep, storage.EntityTypeRecovery} {
		result := processor.Process(t.Context(), storage.Notification{
			EntityType: entityType,
			EntityID:   sleepID,
			Action:     storage.ActionDeleted,
		})
		if !result.Success {
			t.Fatalf("Process(%s) failed", entityType)
		}
	}

	recovery, err := repo.Recoveries.Get(t.Context(), 1)
	if err != nil {
		t.Fatalf("Recoveries.Get() error = %v", err)
	}
	if recovery != nil {
		t.Fatal("recovery still cached after its delete notification")
	}
}
