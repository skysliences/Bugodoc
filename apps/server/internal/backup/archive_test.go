package backup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lifei6671/plaindoc/apps/server/internal/config"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage"
	"gorm.io/gorm"
)

func TestArchiveCapturesSQLiteAndManagedFiles(t *testing.T) {
	ctx := context.Background()
	source, database, folder := setupArchiveTest(t)
	localContent := "document attachment"
	remoteContent := "private office document"
	insertArchiveBlob(t, database, "local", "images/attachment.txt", localContent)
	insertArchiveBlob(t, database, "aliyun-oss", "office/document.docx", remoteContent)
	if err := os.MkdirAll(filepath.Join(source.UploadRoot, "images"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source.UploadRoot, "images", "attachment.txt"), []byte(localContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source.UploadRoot, "avatar.png"), []byte("local avatar"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(folder, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(source.UploadRoot, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	// 图床配置与对象清单来自快照，而非复制文件期间再次访问原库。
	source.OpenRemoteObjects = func(_ context.Context, snapshot *gorm.DB) (func(context.Context, string, string) (io.ReadCloser, error), error) {
		if snapshot == database.ORM {
			t.Fatal("expected remote read configuration from snapshot")
		}
		return func(_ context.Context, provider, key string) (io.ReadCloser, error) {
			if provider != "aliyun-oss" || key != "office/document.docx" {
				t.Fatalf("unexpected asset %s/%s", provider, key)
			}
			return io.NopCloser(strings.NewReader(remoteContent)), nil
		}, nil
	}
	archivePath := filepath.Join(folder, "backup.zip")
	if err := source.Create(ctx, archivePath); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	entries := readArchiveEntries(t, archive.File)
	if len(entries) != 5 || entries["uploads/images/attachment.txt"] != localContent ||
		entries["uploads/avatar.png"] != "local avatar" || entries["remote/aliyun-oss/office/document.docx"] != remoteContent {
		t.Fatal("incorrect ZIP contents")
	}
	var manifest archiveManifest
	if err := json.Unmarshal([]byte(entries["manifest.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.FormatVersion != 1 || manifest.Database != "database.sqlite" || manifest.Uploads != 2 || manifest.RemoteObjects != 1 {
		t.Fatalf("incorrect manifest: %+v", manifest)
	}
	restoredPath := filepath.Join(folder, "restored.sqlite")
	if err := os.WriteFile(restoredPath, []byte(entries[manifest.Database]), 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := storage.OpenDatabase(storage.OpenConfig{Driver: "sqlite", DSN: restoredPath})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var count int
	if err := restored.SQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM file_blobs").Scan(&count); err != nil || count != 2 {
		t.Fatalf("restored file blobs = %d, %v", count, err)
	}
}

func TestArchiveRejectsMissingUnsafeAndCorruptObjects(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		key     string
		payload string
		wantErr string
	}{
		{name: "missing", key: "missing.txt", wantErr: "缺失"},
		{name: "traversal", key: "../secret.txt", wantErr: "非法存储对象路径"},
		{name: "corrupt", key: "corrupt.txt", payload: "corrupt", wantErr: "哈希"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			source, database, folder := setupArchiveTest(t)
			insertArchiveBlob(t, database, "local", scenario.key, "correct")
			if err := os.Mkdir(source.UploadRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			if scenario.payload != "" {
				if err := os.WriteFile(filepath.Join(source.UploadRoot, scenario.key), []byte(scenario.payload), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			archivePath := filepath.Join(folder, "backup.zip")
			if err := source.Create(context.Background(), archivePath); err == nil || !strings.Contains(err.Error(), scenario.wantErr) {
				t.Fatalf("archive error = %v, want %s", err, scenario.wantErr)
			}
			if _, err := os.Stat(archivePath); !os.IsNotExist(err) {
				t.Fatalf("partial archive remained: %v", err)
			}
		})
	}
}

func setupArchiveTest(t *testing.T) (ArchiveSource, *storage.Database, string) {
	t.Helper()
	folder := t.TempDir()
	dsn := "file:" + filepath.Join(folder, "source.sqlite") + "?_pragma=journal_mode(WAL)"
	database, err := storage.OpenDatabase(storage.OpenConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUp(context.Background(), database.ORM, database.Driver); err != nil {
		t.Fatal(err)
	}
	return ArchiveSource{
		DB:         database.ORM,
		Database:   config.DatabaseConfig{Driver: database.Driver, DSN: dsn},
		UploadRoot: filepath.Join(folder, "uploads"),
	}, database, folder
}

func insertArchiveBlob(t *testing.T, database *storage.Database, provider, key, content string) {
	t.Helper()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	if _, err := database.SQL.Exec(`INSERT INTO file_blobs
		(blob_id, storage_provider, object_key, size_bytes, content_hash_algo, content_hash)
		VALUES (?, ?, ?, ?, 'sha256', ?)`, hash, provider, key, len(content), hash); err != nil {
		t.Fatal(err)
	}
}

func readArchiveEntries(t *testing.T, files []*zip.File) map[string]string {
	t.Helper()
	entries := make(map[string]string, len(files))
	for _, entry := range files {
		file, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[entry.Name] = string(content)
	}
	return entries
}
