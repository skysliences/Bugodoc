package service

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/backup"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage/repository"
)

func TestNextBackupTimeUsesCalendarAndDST(t *testing.T) {
	for _, test := range []struct{ zone, clock, now, expected string }{
		{"Asia/Shanghai", "03:00", "2026-12-02T18:59:00Z", "2026-12-02T19:00:00Z"},
		{"Asia/Shanghai", "03:00", "2026-12-02T19:00:00Z", "2026-12-03T19:00:00Z"},
		{"America/New_York", "02:30", "2026-03-08T05:00:00Z", "2026-03-08T07:00:00Z"},
		{"America/New_York", "01:30", "2026-11-01T06:00:00Z", "2026-11-02T06:30:00Z"},
	} {
		location, minute, err := backupSchedule(test.zone, test.clock)
		if err != nil {
			t.Fatal(err)
		}
		now, err := time.Parse(time.RFC3339, test.now)
		if err != nil {
			t.Fatal(err)
		}
		if actual := nextBackupTime(now, location, minute).Format(time.RFC3339); actual != test.expected {
			t.Errorf("%s %s after %s = %s, want %s", test.zone, test.clock, test.now, actual, test.expected)
		}
	}
}

func TestScheduledBackupClaimsOverdueRunOnceAndPersistsResult(t *testing.T) {
	db, err := storage.OpenDatabase(storage.OpenConfig{
		Driver: storage.DriverSQLite,
		DSN:    "file:" + filepath.Join(t.TempDir(), "backup.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := storage.MigrateUp(t.Context(), db.ORM, db.Driver); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewBackupRepository(db.ORM)
	archiveStarted := make(chan struct{})
	resumeArchive := make(chan struct{})
	defer close(resumeArchive)
	archive := func(ctx context.Context, path string) error {
		close(archiveStarted)
		select {
		case <-resumeArchive:
			return os.WriteFile(path, []byte("backup payload"), 0o600)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewAdminBackupService(t.Context(), repo, nil, logger, "scheduled-test-key", archive)
	other := NewAdminBackupService(t.Context(), repo, nil, logger, "scheduled-test-key", archive)
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)
	svc.now, other.now = func() time.Time { return now }, func() time.Time { return now }
	svc.upload = func(_ context.Context, destination backup.Destination, path, objectName string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(data) != "backup payload" || destination.SessionToken != "test-session-token" || filepath.Base(path) != objectName {
			t.Error("upload did not receive the prepared backup and saved credentials")
		}
		return nil
	}
	sealed, err := svc.sealCredentials(backup.Destination{Channel: backup.ChannelCTFile, SessionToken: "test-session-token"})
	if err != nil {
		t.Fatal(err)
	}
	overdue := now.AddDate(0, 0, -2)
	saved, err := svc.save(t.Context(), nil, backupState{
		BackupSettings: BackupSettings{
			Enabled: true, Time: "03:00", TimeZone: "UTC", NextRunAt: &overdue,
			Destination: BackupDestinationView{Channel: backup.ChannelCTFile, SecretConfigured: true},
		},
		SealedCredentials: sealed,
	}, nil)
	if err != nil || !saved {
		t.Fatalf("save scheduled backup: %v", err)
	}
	claimed, err := svc.claimBackup(t.Context(), "", "")
	if err != nil || claimed.Status == nil || claimed.Status.State != "running" {
		t.Fatalf("claim scheduled backup: %+v, %v", claimed, err)
	}
	select {
	case <-archiveStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("backup did not start")
	}
	second, err := other.claimBackup(t.Context(), "", "")
	if err != nil || second.Status == nil || second.Status.ObjectName != claimed.Status.ObjectName {
		t.Fatalf("second server did not observe the active run: %+v, %v", second.Status, err)
	}
	// Keep the active run deterministic while testing the second server's claim.
	select {
	case resumeArchive <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("could not resume backup")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, _, err := svc.load(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if state.Status.State == "succeeded" {
			expected := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
			if state.RunID != "" || state.Status.FinishedAt == nil || !state.NextRunAt.Equal(expected) {
				t.Fatalf("unexpected final backup state: %+v", state)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("backup did not persist successful status")
}
