package backup

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

type mysqlArchiveTable struct {
	TableName string
	Engine    string
}

func dumpMySQL(tx *gorm.DB, snapshotPath string) (resultErr error) {
	var tables []mysqlArchiveTable
	if err := tx.Raw(`SELECT TABLE_NAME AS table_name, ENGINE AS engine FROM INFORMATION_SCHEMA.TABLES
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME`).Scan(&tables).Error; err != nil {
		return err
	}
	file, err := os.OpenFile(snapshotPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	output := bufio.NewWriter(file)
	defer func() { resultErr = errors.Join(resultErr, output.Flush()) }()
	_, err = output.WriteString("SET NAMES utf8mb4;\nSET time_zone = '+00:00';\n" +
		"SET @bugodoc_old_fks = @@FOREIGN_KEY_CHECKS;\nSET FOREIGN_KEY_CHECKS = 0;\n" +
		"SET @bugodoc_old_sql_mode = @@SQL_MODE;\nSET SQL_MODE = 'NO_AUTO_VALUE_ON_ZERO';\n")
	if err != nil {
		return err
	}
	for _, table := range tables {
		if !strings.EqualFold(table.Engine, "InnoDB") {
			return fmt.Errorf("表 %s 使用无法进行一致性快照的 MySQL 存储引擎", table.TableName)
		}
		if err := dumpMySQLTable(tx, output, table.TableName); err != nil {
			return fmt.Errorf("归档 MySQL 表 %s: %w", table.TableName, err)
		}
	}
	_, err = output.WriteString("SET SQL_MODE = @bugodoc_old_sql_mode;\nSET FOREIGN_KEY_CHECKS = @bugodoc_old_fks;\n")
	return err
}

func dumpMySQLTable(tx *gorm.DB, output *bufio.Writer, name string) error {
	quotedName := quoteMySQLArchiveIdentifier(name)
	var tableName, definition string
	if err := tx.Raw("SHOW CREATE TABLE "+quotedName).Row().Scan(&tableName, &definition); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(output, "\n%s;\n", definition); err != nil {
		return err
	}
	var columns []string
	if err := tx.Raw(`SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		AND EXTRA NOT LIKE '%VIRTUAL GENERATED%' AND EXTRA NOT LIKE '%STORED GENERATED%'
		ORDER BY ORDINAL_POSITION`, name).Scan(&columns).Error; err != nil {
		return err
	}
	if len(columns) == 0 {
		return errors.New("没有可归档的列")
	}
	for i, column := range columns {
		columns[i] = quoteMySQLArchiveIdentifier(column)
	}
	fields := strings.Join(columns, ", ")
	rows, err := tx.Raw("SELECT " + fields + " FROM " + quotedName).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	columnTypes, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	values := make([]any, len(columns))
	scanTargets := make([]any, len(columns))
	for i := range columns {
		scanTargets[i] = &values[i]
	}
	rowPrefix := "INSERT INTO " + quotedName + " (" + fields + ") VALUES ("
	for rows.Next() {
		if err := rows.Scan(scanTargets...); err != nil {
			return err
		}
		if _, err := output.WriteString(rowPrefix); err != nil {
			return err
		}
		for i, value := range values {
			if i > 0 {
				if _, err := output.WriteString(", "); err != nil {
					return err
				}
			}
			if err := writeMySQLArchiveValue(output, columnTypes[i].DatabaseTypeName(), value); err != nil {
				return err
			}
		}
		if _, err := output.WriteString(");\n"); err != nil {
			return err
		}
	}
	return rows.Err()
}

func quoteMySQLArchiveIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func writeMySQLArchiveValue(output io.StringWriter, columnType string, value any) error {
	var literal string
	switch data := value.(type) {
	case nil:
		literal = "NULL"
	case int64:
		literal = strconv.FormatInt(data, 10)
	case uint64:
		literal = strconv.FormatUint(data, 10)
	case float64:
		literal = strconv.FormatFloat(data, 'g', -1, 64)
	case float32:
		literal = strconv.FormatFloat(float64(data), 'g', -1, 32)
	case bool:
		literal = "0"
		if data {
			literal = "1"
		}
	case string:
		literal = mysqlArchiveHexValue(columnType, []byte(data))
	case []byte:
		literal = mysqlArchiveHexValue(columnType, data)
	default:
		return errors.New("不支持的 MySQL 备份字段类型")
	}
	_, err := output.WriteString(literal)
	return err
}

func mysqlArchiveHexValue(columnType string, value []byte) string {
	literal := "X'" + hex.EncodeToString(value) + "'"
	switch columnType {
	case "BIT", "BINARY", "VARBINARY", "TINYBLOB", "BLOB", "MEDIUMBLOB", "LONGBLOB", "GEOMETRY":
		return literal
	default:
		return "CONVERT(" + literal + " USING utf8mb4)"
	}
}
