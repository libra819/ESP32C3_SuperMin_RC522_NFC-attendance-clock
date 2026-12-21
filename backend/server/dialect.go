package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	mssql "github.com/microsoft/go-mssqldb"
)

// dialect 封裝 MySQL/MariaDB 與 SQL Server 的差異。
//
// 查詢一律以 {snake_case} 表示資料表與欄位、以 ? 表示參數：
// MySQL 產生 `employee_no`，SQL Server 產生 [EmployeeNo] 與 @p1。
type dialect struct {
	label       string // 設定與 API 使用的名稱
	driver      string // database/sql 的驅動名稱
	defaultPort string
	pascalCase  bool
	lockHint    string // 接在資料表名稱後
	lockSuffix  string // 接在查詢最後
}

var (
	mysqlDialect = &dialect{label: "mysql", driver: "mysql", defaultPort: "3306", lockSuffix: " FOR UPDATE"}
	mssqlDialect = &dialect{label: "sqlsrv", driver: "sqlserver", defaultPort: "1433", pascalCase: true, lockHint: " WITH (UPDLOCK, HOLDLOCK)"}
)

func dialectFor(name string) (*dialect, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "mysql", "mariadb":
		return mysqlDialect, nil
	case "sqlsrv", "mssql", "sqlserver":
		return mssqlDialect, nil
	}
	return nil, fmt.Errorf("資料庫類型必須是 mysql、mariadb 或 sqlsrv（目前為 %q）", name)
}

var sqlToken = regexp.MustCompile(`\{[a-z_]+\}|\?`)

func (d *dialect) sql(query string) string {
	n := 0
	return sqlToken.ReplaceAllStringFunc(query, func(tok string) string {
		if tok == "?" {
			if !d.pascalCase {
				return tok
			}
			n++
			return "@p" + strconv.Itoa(n)
		}
		name := tok[1 : len(tok)-1]
		if !d.pascalCase {
			return "`" + name + "`"
		}
		var b strings.Builder
		for _, part := range strings.Split(name, "_") {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
		return "[" + b.String() + "]"
	})
}

// page 回傳分頁語法與依序對應的參數；查詢必須已有 ORDER BY。
func (d *dialect) page(limit, offset int) (string, []any) {
	if d == mssqlDialect {
		return " OFFSET ? ROWS FETCH NEXT ? ROWS ONLY", []any{offset, limit}
	}
	return " LIMIT ? OFFSET ?", []any{limit, offset}
}

// insert 執行 INSERT 並回傳自動編號。
func (d *dialect) insert(ctx context.Context, tx *sql.Tx, query string, args ...any) (int64, error) {
	if d == mssqlDialect {
		var id int64
		err := tx.QueryRowContext(ctx, d.sql(query)+"; SELECT CAST(SCOPE_IDENTITY() AS BIGINT)", args...).Scan(&id)
		return id, err
	}
	res, err := tx.ExecContext(ctx, d.sql(query), args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func isDuplicateKey(err error) bool {
	if e, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return e.Number == 1062
	}
	if e, ok := errors.AsType[mssql.Error](err); ok {
		return e.Number == 2601 || e.Number == 2627
	}
	return false
}

func openDB(ctx context.Context, d *dialect, dsn string) (*sql.DB, error) {
	if d == mysqlDialect {
		c, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, err
		}
		// 時間欄位沒有時區；統一以 UTC 讀出「牆上時間」，再由 store 套用 TIMEZONE。
		c.ParseTime, c.Loc = true, time.UTC
		dsn = c.FormatDSN()
	}
	db, err := sql.Open(d.driver, dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)

	if err := checkSchema(ctx, db, d); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// checkSchema 在啟動時就找出連線或資料表問題，而不是等到第一次刷卡才失敗。
func checkSchema(ctx context.Context, db *sql.DB, d *dialect) error {
	for _, q := range []string{
		`SELECT {employee_no}, {employee_name}, {card_number}, {is_active}, {updated_by}, {updated_at} FROM {employees} WHERE 1 = 0`,
		`SELECT {record_id}, {employee_no}, {employee_name}, {card_number}, {status}, {punch_time}, {created_at}, {updated_at} FROM {attendance_records} WHERE 1 = 0`,
	} {
		rows, err := db.QueryContext(ctx, d.sql(q))
		if err != nil {
			return fmt.Errorf("資料庫連線或資料表檢查失敗（若缺少 status 欄位，請先執行 backend/SQL 內的 add_attendance_status.sql）：%w", err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	if d == mssqlDialect {
		var identity sql.NullInt64
		err := db.QueryRowContext(ctx, `SELECT COLUMNPROPERTY(OBJECT_ID(N'AttendanceRecords'), N'RecordId', 'IsIdentity')`).Scan(&identity)
		if err != nil {
			return err
		}
		if identity.Int64 != 1 {
			return errors.New("AttendanceRecords.RecordId 必須是 IDENTITY 欄位，否則無法新增打卡紀錄")
		}
	}
	return nil
}
