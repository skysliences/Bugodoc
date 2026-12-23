package repository

import (
	"context"

	"gorm.io/gorm"
)

// sqliteIdleConns 是 sqlite 连接池的空闲连接上限（与 storage/db.go 中的配置一致）。
const sqliteIdleConns = 2

// RunTx 在事务中执行 fn，语义与 gorm.DB.Transaction 相同，但额外修补了一个
// SQLite 写锁泄漏问题：
//
//	database/sql 在 COMMIT 本身返回错误（例如 SQLITE_BUSY / database is locked）时，
//	仍会把连接放回连接池；而 SQLite 驱动层的事务并没有结束 —— 写锁（WAL write lock）
//	继续被这条连接占着且无人释放。此后进程内所有写入都会一直报
//	“database is locked (5) (SQLITE_BUSY)”，直到重启。
//
// 因此这里在 Commit 失败时把空闲连接全部丢弃（关闭），确保“中毒”的连接不会留在池里。
func RunTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	// 已在事务里（db 本身是事务句柄）时沿 GORM 的嵌套事务语义（SAVEPOINT）。
	if db.Statement != nil {
		if committer, ok := db.Statement.ConnPool.(gorm.TxCommitter); ok && committer != nil {
			return db.WithContext(ctx).Transaction(fn)
		}
	}

	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return tx.Error
	}

	closed := false
	defer func() {
		if !closed {
			_ = tx.Rollback().Error
		}
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit().Error; err != nil {
		discardIdleSQLiteConns(db)
		return err
	}
	closed = true
	return nil
}

// discardIdleSQLiteConns 关闭 sqlite 连接池里所有空闲连接（含刚被放回的连接），
// 随后恢复原来的空闲上限。
func discardIdleSQLiteConns(db *gorm.DB) {
	if db == nil || db.Dialector == nil || db.Dialector.Name() != "sqlite" {
		return
	}
	sqlDB, err := db.DB()
	if err != nil || sqlDB == nil {
		return
	}
	// SetMaxIdleConns(0) 会立即关闭池中所有空闲连接；再恢复默认上限。
	sqlDB.SetMaxIdleConns(0)
	sqlDB.SetMaxIdleConns(sqliteIdleConns)
}
