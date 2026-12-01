package storage

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lifei6671/plaindoc/apps/server/internal/storage/models"
)

func TestMigrateDocumentAPIKeyScopesPreservesLegacyGrants(t *testing.T) {
	ctx := context.Background()
	database, err := OpenDatabase(OpenConfig{
		Driver: DriverSQLite,
		DSN:    "file:document-api-key-scope-migration?mode=memory&cache=shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := MigrateUp(ctx, database.ORM, DriverSQLite); err != nil {
		t.Fatal(err)
	}
	migrations, err := LoadMigrations(DriverSQLite)
	if err != nil {
		t.Fatal(err)
	}
	var scopeMigration Migration
	for _, migration := range migrations {
		if migration.Name == "document_api_key_scopes" {
			scopeMigration = migration
			break
		}
	}
	if scopeMigration.Version != 47 {
		t.Fatalf("expected API key scope migration, got version %d", scopeMigration.Version)
	}
	if err := applyMigrationDown(ctx, database.SQL, DriverSQLite, scopeMigration); err != nil {
		t.Fatal(err)
	}

	user := models.User{
		UserID: "legacy-key-owner", Email: "legacy-key-owner@example.test", Name: "Legacy key owner",
		Status: models.EntityStatusActive,
	}
	if err := database.ORM.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const id = "legacy-key"
	digest := strings.Repeat("f", 64)
	if _, err := database.SQL.ExecContext(ctx, `INSERT INTO document_api_keys
		(api_key_id, token_hash, user_id, name, can_create, can_update, mfa_generation, created_at, last_used_at)
		VALUES (?, ?, ?, ?, TRUE, FALSE, 2, ?, ?)`, id, digest, user.UserID, "legacy", now, now); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrationUp(ctx, database.SQL, DriverSQLite, scopeMigration); err != nil {
		t.Fatal(err)
	}
	var legacy models.DocumentAPIKey
	if err := database.ORM.Take(&legacy, models.DocumentAPIKeyColumns.APIKeyID+" = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if legacy.UserID != user.UserID || legacy.TokenHash != digest || !legacy.CanCreate || legacy.CanUpdate ||
		legacy.CanRead || legacy.CanManage || legacy.CanFiles || legacy.CanExport || legacy.MFAGeneration != 2 ||
		legacy.LastUsedAt == nil || !legacy.LastUsedAt.Equal(now) {
		t.Fatal("API key attributes changed during upgrade")
	}

	reader := models.DocumentAPIKey{
		APIKeyID: "new-reader-key", TokenHash: strings.Repeat("c", 64),
		UserID: user.UserID, Name: "reader", CanRead: true, CreatedAt: now,
	}
	if err := database.ORM.Create(&reader).Error; err != nil {
		t.Fatal(err)
	}
	if err := applyMigrationDown(ctx, database.SQL, DriverSQLite, scopeMigration); err == nil {
		t.Fatal("expected rollback to reject a key that cannot be represented in the legacy schema")
	}
	var preserved models.DocumentAPIKey
	if err := database.ORM.Take(&preserved, models.DocumentAPIKeyColumns.APIKeyID+" = ?", reader.APIKeyID).Error; err != nil || !preserved.CanRead {
		t.Fatalf("expected the new grant to survive a rejected rollback: %v", err)
	}
}
