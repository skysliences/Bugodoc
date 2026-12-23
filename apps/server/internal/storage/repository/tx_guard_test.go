package repository

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type runTxTestItem struct {
	ID   uint
	Name string
}

func openRunTxTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dialector := gormsqlite.New(gormsqlite.Config{
		DriverName: "sqlite",
		DSN:        "file:" + t.Name() + "?mode=memory&cache=shared&_pragma=busy_timeout(5000)",
	})
	db, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite test db: %v", err)
	}
	sqlDB, err := db.DB()
	if err == nil {
		sqlDB.SetMaxOpenConns(4)
		sqlDB.SetMaxIdleConns(2)
	}
	if err := db.AutoMigrate(&runTxTestItem{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestRunTx_CommitsAndRollsBack(t *testing.T) {
	db := openRunTxTestDB(t)

	// 成功路径：提交
	if err := RunTx(context.Background(), db, func(tx *gorm.DB) error {
		return tx.Create(&runTxTestItem{Name: "committed"}).Error
	}); err != nil {
		t.Fatalf("RunTx commit path: %v", err)
	}

	var count int64
	if err := db.Model(&runTxTestItem{}).Where("name = ?", "committed").Count(&count).Error; err != nil {
		t.Fatalf("count committed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 committed row, got %d", count)
	}

	// 失败路径：回滚，且错误原样返回
	boom := errors.New("boom")
	err := RunTx(context.Background(), db, func(tx *gorm.DB) error {
		if err := tx.Create(&runTxTestItem{Name: "rolled-back"}).Error; err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected boom error, got %v", err)
	}
	if err := db.Model(&runTxTestItem{}).Where("name = ?", "rolled-back").Count(&count).Error; err != nil {
		t.Fatalf("count rolled-back: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected rolled-back row absent, got %d", count)
	}
}

// TestRunTx_NestedTxUsesSavepoint 模拟 CreateSpaceWithDocument 里的嵌套调用：
// 外层事务里的仓储副本（db=tx）再次调用 RunTx 时，必须走 GORM 的 SAVEPOINT 语义，
// 而不是在事务句柄上再 Begin 一个新事务。
func TestRunTx_NestedTxUsesSavepoint(t *testing.T) {
	db := openRunTxTestDB(t)

	err := RunTx(context.Background(), db, func(tx *gorm.DB) error {
		if err := tx.Create(&runTxTestItem{Name: "outer"}).Error; err != nil {
			return err
		}
		return RunTx(context.Background(), tx, func(inner *gorm.DB) error {
			return inner.Create(&runTxTestItem{Name: "inner"}).Error
		})
	})
	if err != nil {
		t.Fatalf("nested RunTx: %v", err)
	}
	var count int64
	if err := db.Model(&runTxTestItem{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 rows after nested commit, got %d", count)
	}
}

// 源码级守卫：仓储层不应再直接用 gorm 的 Transaction（它会在 COMMIT 失败时把
// 仍持有 SQLite 写锁的连接放回连接池，导致后续写入永远 SQLITE_BUSY）。
func TestRunTx_NoRawGormTransactionInRepository(t *testing.T) {
	for _, name := range []string{
		"gorm_workspace_repository.go",
		"gorm_space_repository.go",
		"gorm_document_repository.go",
	} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if strings.Contains(string(data), ".WithContext(ctx).Transaction(func(tx *gorm.DB)") {
			t.Fatalf("%s still uses gorm Transaction directly; use RunTx instead", name)
		}
	}
}
