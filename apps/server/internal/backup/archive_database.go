package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/lifei6671/plaindoc/apps/server/internal/storage"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func (s ArchiveSource) snapshot(ctx context.Context, driver string, workDir string) (string, archiveObjects, error) {
	switch driver {
	case storage.DriverSQLite:
		const entry = "database.sqlite"
		snapshotPath := filepath.Join(workDir, entry)
		sqlDB, err := s.DB.DB()
		if err != nil {
			return "", archiveObjects{}, err
		}
		// 在线快照包括 WAL 中已提交的数据，文件清单也从同一个数据库副本读取。
		if _, err := sqlDB.ExecContext(ctx, "VACUUM INTO ?", snapshotPath); err != nil {
			return "", archiveObjects{}, err
		}
		dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(snapshotPath), RawQuery: "mode=ro"}
		snapshot, err := storage.OpenDatabase(storage.OpenConfig{Driver: driver, DSN: dsn.String()})
		if err != nil {
			return "", archiveObjects{}, err
		}
		defer snapshot.Close()
		objects, err := s.loadObjects(ctx, snapshot.ORM)
		return entry, objects, err
	case storage.DriverMySQL:
		const entry = "database.sql"
		objects, err := s.snapshotMySQL(ctx, filepath.Join(workDir, entry))
		return entry, objects, err
	case storage.DriverPostgres:
		const entry = "database.dump"
		objects, err := s.snapshotPostgres(ctx, filepath.Join(workDir, entry))
		return entry, objects, err
	default:
		return "", archiveObjects{}, errors.New("不支持的备份数据库类型")
	}
}

func (s ArchiveSource) snapshotMySQL(ctx context.Context, snapshotPath string) (archiveObjects, error) {
	dsn, err := mysql.ParseDSN(s.Database.DSN)
	if err != nil {
		return archiveObjects{}, errors.New("无法解析 MySQL 备份连接配置")
	}
	if dsn.Params == nil {
		dsn.Params = make(map[string]string)
	}
	// 独立连接的 TIMESTAMP 按 UTC 导出，避免本地时区或夏令时改变恢复值。
	dsn.Params["time_zone"] = "'+00:00'"
	dsn.Params["sql_mode"] = "'NO_AUTO_VALUE_ON_ZERO'"
	dsn.Params["sql_quote_show_create"] = "1"
	dsn.ParseTime = false
	if err := dsn.Apply(mysql.Charset("utf8mb4", "")); err != nil {
		return archiveObjects{}, errors.New("无法设置 MySQL 备份连接字符集")
	}
	snapshot, err := storage.OpenDatabase(storage.OpenConfig{Driver: storage.DriverMySQL, DSN: dsn.FormatDSN()})
	if err != nil {
		return archiveObjects{}, errors.New("无法建立 MySQL 备份连接")
	}
	defer snapshot.Close()
	var objects archiveObjects
	err = snapshot.ORM.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		objects, err = s.loadObjects(ctx, tx)
		if err != nil {
			return err
		}
		return dumpMySQL(tx, snapshotPath)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return objects, err
}

func (s ArchiveSource) snapshotPostgres(ctx context.Context, snapshotPath string) (archiveObjects, error) {
	pgDump, err := exec.LookPath("pg_dump")
	if err != nil {
		return archiveObjects{}, errors.New("无法找到 PostgreSQL 客户端 pg_dump")
	}
	conn, err := pgx.ParseConfig(s.Database.DSN)
	if err != nil {
		return archiveObjects{}, errors.New("无法解析 PostgreSQL 备份连接配置")
	}
	serviceFile, err := writePostgresBackupService(filepath.Dir(snapshotPath), s.Database.DSN, conn)
	if err != nil {
		return archiveObjects{}, err
	}
	var objects archiveObjects
	err = s.DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).WithContext(ctx).
		Transaction(func(tx *gorm.DB) error {
			var snapshotID string
			if err := tx.Raw("SELECT pg_export_snapshot()").Row().Scan(&snapshotID); err != nil {
				return fmt.Errorf("导出 PostgreSQL 事务快照: %w", err)
			}
			var err error
			objects, err = s.loadObjects(ctx, tx)
			if err != nil {
				return err
			}
			// pg_dump 和对象清单共享数据库快照，事务保持到备份命令完成。
			command := exec.CommandContext(ctx, pgDump, "--no-password", "--format=custom", "--no-owner", "--no-privileges",
				"--dbname=service=bugodoc-backup", "--snapshot="+snapshotID, "--file="+snapshotPath)
			command.Env = append(command.Environ(), "PGSERVICEFILE="+serviceFile, "PGSERVICE=bugodoc-backup", "DB_DSN=")
			if err := command.Run(); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				// 客户端输出可能包含连接配置，日志仅保留退出状态。
				return fmt.Errorf("pg_dump 执行失败，请检查客户端版本与数据库权限: %w", err)
			}
			return nil
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return objects, err
}

func writePostgresBackupService(workDir string, dsn string, conn *pgx.ConnConfig) (string, error) {
	settings, err := postgresBackupDSNOptions(dsn)
	if err != nil {
		return "", err
	}
	settings["host"] = conn.Host
	settings["port"] = strconv.Itoa(int(conn.Port))
	settings["dbname"] = conn.Database
	settings["user"] = conn.User
	settings["password"] = conn.Password
	if conn.TLSConfig == nil {
		settings["sslmode"] = "disable"
	}
	var data strings.Builder
	data.WriteString("[bugodoc-backup]\n")
	for _, key := range []string{"host", "port", "dbname", "user", "password", "sslmode", "sslcert", "sslkey", "sslpassword", "sslrootcert", "sslsni", "krbsrvname", "connect_timeout"} {
		value := settings[key]
		if strings.ContainsAny(value, "\r\n\x00") {
			return "", errors.New("PostgreSQL 备份连接配置含有不支持的控制字符")
		}
		if value != "" {
			fmt.Fprintf(&data, "%s=%s\n", key, value)
		}
	}
	file := filepath.Join(workDir, "postgresql-service.conf")
	if err := os.WriteFile(file, []byte(data.String()), 0o600); err != nil {
		return "", fmt.Errorf("创建 PostgreSQL 备份连接文件: %w", err)
	}
	return file, nil
}

func postgresBackupDSNOptions(dsn string) (map[string]string, error) {
	settings := make(map[string]string)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsedURL, err := url.Parse(dsn)
		if err != nil {
			return nil, errors.New("无法解析 PostgreSQL 备份连接地址")
		}
		for key, values := range parsedURL.Query() {
			settings[key] = values[0]
		}
		return settings, nil
	}
	const whitespace = " \t\r\n\v\f"
	for dsn = strings.TrimSpace(dsn); dsn != ""; dsn = strings.TrimSpace(dsn) {
		key, rest, found := strings.Cut(dsn, "=")
		if !found || strings.TrimSpace(key) == "" {
			return nil, errors.New("无法解析 PostgreSQL 备份连接参数")
		}
		rest = strings.TrimLeft(rest, whitespace)
		quoted := strings.HasPrefix(rest, "'")
		if quoted {
			rest = rest[1:]
		}
		var value strings.Builder
		i := 0
		for ; i < len(rest); i++ {
			char := rest[i]
			if (quoted && char == '\'') || (!quoted && strings.ContainsRune(whitespace, rune(char))) {
				break
			}
			if char == '\\' && i+1 < len(rest) {
				i++
				char = rest[i]
			}
			value.WriteByte(char)
		}
		if quoted {
			if i == len(rest) {
				return nil, errors.New("无法解析 PostgreSQL 备份连接参数")
			}
			i++
		}
		settings[strings.TrimSpace(key)] = value.String()
		dsn = rest[i:]
	}
	return settings, nil
}
