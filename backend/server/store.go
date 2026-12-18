package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// dbTimeLayout 是 MySQL DATETIME 與 SQL Server DATETIME/DATETIME2 都能正確解析，
// 且不受 SQL Server 語言設定影響的格式。
const dbTimeLayout = "2006-01-02T15:04:05.000"

var (
	errEmployeeNotFound = errors.New("找不到這位員工")
	errCardNotFound     = errors.New("這張卡片尚未登記")
	errRecordNotFound   = errors.New("找不到這筆打卡紀錄")
	errEmployeeInactive = errors.New("這位員工已停用")
	errCardTaken        = errors.New("這張卡片已登記給其他員工")
	errCardAmbiguous    = errors.New("這張卡片在資料庫中對應到多位員工，請先修正資料")
)

type employee struct {
	EmployeeNo   string  `json:"employee_no"`
	EmployeeName string  `json:"employee_name"`
	CardNumber   *string `json:"card_number"`
	IsActive     bool    `json:"is_active"`
}

type attendanceRecord struct {
	RecordID     int64      `json:"record_id"`
	EmployeeNo   string     `json:"employee_no"`
	EmployeeName string     `json:"employee_name"`
	CardNumber   *string    `json:"card_number"`
	PunchTime    time.Time  `json:"punch_time"`
	CreatedAt    *time.Time `json:"created_at"`
	UpdatedAt    *time.Time `json:"updated_at"`
}

type recordFilter struct {
	EmployeeNo string
	CardNumber string
	From, To   time.Time // From <= punch_time < To；零值表示不限制
	Limit      int
	Offset     int
}

type store struct {
	db   *sql.DB
	d    *dialect
	loc  *time.Location
	name string // 連線字串名稱
}

type connectionInfo struct {
	ConnectionName *string `json:"connection_name"`
	Driver         string  `json:"driver"`
	Database       string  `json:"database"`
	Version        string  `json:"version"`
}

// connectionInfo 向資料庫詢問目前實際連到哪裡，而不是回報設定值。
func (s *store) connectionInfo(ctx context.Context) (connectionInfo, error) {
	info := connectionInfo{Driver: s.d.label}
	if s.name != "" {
		info.ConnectionName = &s.name
	}
	query := `SELECT DATABASE(), VERSION()`
	if s.d == mssqlDialect {
		query = `SELECT DB_NAME(), CAST(SERVERPROPERTY('ProductVersion') AS NVARCHAR(128))`
	}
	return info, s.db.QueryRowContext(ctx, query).Scan(&info.Database, &info.Version)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *store) toDB(t time.Time) string { return t.In(s.loc).Format(dbTimeLayout) }

func (s *store) now() string { return s.toDB(time.Now()) }

// fromDB 將資料庫的牆上時間解讀為設定的時區。
func (s *store) fromDB(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), s.loc)
}

func (s *store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- 員工卡號 ----

const (
	employeeColumns = `SELECT {employee_no}, {employee_name}, {card_number}, {is_active} FROM {employees}`
	// 比對時忽略分隔符號，讓 74-10-37-94、74:10:37:94 與 74103794 視為同一張卡。
	cardMatch = `REPLACE(REPLACE(REPLACE({card_number}, '-', ''), ':', ''), ' ', '') = ?`
)

var cardSeparators = strings.NewReplacer("-", "", ":", "", " ", "")

func (s *store) lockable(query, where string, lock bool) string {
	if lock {
		return s.d.sql(query + s.d.lockHint + where + s.d.lockSuffix)
	}
	return s.d.sql(query + where)
}

func (s *store) employeeByNo(ctx context.Context, q querier, no string, lock bool) (employee, error) {
	var e employee
	err := q.QueryRowContext(ctx, s.lockable(employeeColumns, ` WHERE {employee_no} = ?`, lock), no).
		Scan(&e.EmployeeNo, &e.EmployeeName, &e.CardNumber, &e.IsActive)
	if errors.Is(err, sql.ErrNoRows) {
		return e, errEmployeeNotFound
	}
	return e, err
}

func (s *store) employeesByCard(ctx context.Context, q querier, card string, lock bool) ([]employee, error) {
	rows, err := q.QueryContext(ctx, s.lockable(employeeColumns, ` WHERE `+cardMatch, lock), cardSeparators.Replace(card))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []employee
	for rows.Next() {
		var e employee
		if err := rows.Scan(&e.EmployeeNo, &e.EmployeeName, &e.CardNumber, &e.IsActive); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *store) employeeByCard(ctx context.Context, q querier, card string) (employee, error) {
	found, err := s.employeesByCard(ctx, q, card, false)
	switch {
	case err != nil:
		return employee{}, err
	case len(found) == 0:
		return employee{}, errCardNotFound
	case len(found) > 1:
		return employee{}, errCardAmbiguous
	}
	return found[0], nil
}

// registerCard 登記或更換員工卡號。SQL Server 的 CardNumber 沒有唯一索引，
// 因此在交易內鎖定後檢查；先掃卡號再取員工，讓並行登記以相同順序取得鎖定。
func (s *store) registerCard(ctx context.Context, no, card string) (employee, error) {
	var e employee
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		owners, err := s.employeesByCard(ctx, tx, card, true)
		if err != nil {
			return err
		}
		if e, err = s.employeeByNo(ctx, tx, no, true); err != nil {
			return err
		}
		if !e.IsActive {
			return errEmployeeInactive
		}
		for _, o := range owners {
			if o.EmployeeNo != e.EmployeeNo {
				return errCardTaken
			}
		}
		e.CardNumber = &card
		return s.setCard(ctx, tx, e.EmployeeNo, card)
	})
	if isDuplicateKey(err) {
		err = errCardTaken
	}
	return e, err
}

func (s *store) unregisterCard(ctx context.Context, no string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		e, err := s.employeeByNo(ctx, tx, no, true)
		if err != nil {
			return err
		}
		return s.setCard(ctx, tx, e.EmployeeNo, nil)
	})
}

func (s *store) setCard(ctx context.Context, tx *sql.Tx, no string, card any) error {
	_, err := tx.ExecContext(ctx,
		s.d.sql(`UPDATE {employees} SET {card_number} = ?, {updated_by} = ?, {updated_at} = ? WHERE {employee_no} = ?`),
		card, "nfc-api", s.now(), no)
	return err
}

// ---- 打卡紀錄 ----

const recordColumns = `SELECT {record_id}, {employee_no}, {employee_name}, {card_number}, {punch_time}, {created_at}, {updated_at} FROM {attendance_records}`

func (s *store) scanRecord(scan func(...any) error) (attendanceRecord, error) {
	var r attendanceRecord
	if err := scan(&r.RecordID, &r.EmployeeNo, &r.EmployeeName, &r.CardNumber, &r.PunchTime, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return r, err
	}
	r.PunchTime = s.fromDB(r.PunchTime)
	for _, p := range []*time.Time{r.CreatedAt, r.UpdatedAt} {
		if p != nil {
			*p = s.fromDB(*p)
		}
	}
	return r, nil
}

func (s *store) record(ctx context.Context, q querier, id int64, lock bool) (attendanceRecord, error) {
	r, err := s.scanRecord(q.QueryRowContext(ctx, s.lockable(recordColumns, ` WHERE {record_id} = ?`, lock), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errRecordNotFound
	}
	return r, err
}

func (s *store) listRecords(ctx context.Context, f recordFilter) ([]attendanceRecord, int64, error) {
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		conds, args = append(conds, cond), append(args, arg)
	}
	if f.EmployeeNo != "" {
		add(`{employee_no} = ?`, f.EmployeeNo)
	}
	if f.CardNumber != "" {
		add(cardMatch, cardSeparators.Replace(f.CardNumber))
	}
	if !f.From.IsZero() {
		add(`{punch_time} >= ?`, s.toDB(f.From))
	}
	if !f.To.IsZero() {
		add(`{punch_time} < ?`, s.toDB(f.To))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := s.db.QueryRowContext(ctx, s.d.sql(`SELECT COUNT(*) FROM {attendance_records}`+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, pageArgs := s.d.page(f.Limit, f.Offset)
	rows, err := s.db.QueryContext(ctx,
		s.d.sql(recordColumns+where+` ORDER BY {punch_time} DESC, {record_id} DESC`+page), append(args, pageArgs...)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []attendanceRecord{}
	for rows.Next() {
		r, err := s.scanRecord(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// createRecord 以卡號（刷卡）或員工編號（補打卡）新增紀錄，兩者擇一。
// 補打卡沒有實體刷卡，因此 card_number 保留 NULL。
func (s *store) createRecord(ctx context.Context, card, no string, at time.Time) (attendanceRecord, error) {
	var r attendanceRecord
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var e employee
		var usedCard any
		var err error
		if card != "" {
			if e, err = s.employeeByCard(ctx, tx, card); err != nil {
				return err
			}
			if !e.IsActive {
				return errEmployeeInactive
			}
			usedCard = *e.CardNumber
		} else if e, err = s.employeeByNo(ctx, tx, no, false); err != nil {
			return err
		}

		now := s.now()
		id, err := s.d.insert(ctx, tx,
			`INSERT INTO {attendance_records} ({employee_no}, {employee_name}, {card_number}, {punch_time}, {created_at}, {updated_at}) VALUES (?, ?, ?, ?, ?, ?)`,
			e.EmployeeNo, e.EmployeeName, usedCard, s.toDB(at), now, now)
		if err != nil {
			return err
		}
		r, err = s.record(ctx, tx, id, false)
		return err
	})
	return r, err
}

// updateRecord 修改員工或打卡時間；nil 表示不變。換員工時一併更新姓名快照。
func (s *store) updateRecord(ctx context.Context, id int64, no *string, at *time.Time) (attendanceRecord, error) {
	var r attendanceRecord
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		if r, err = s.record(ctx, tx, id, true); err != nil {
			return err
		}
		if no != nil {
			e, err := s.employeeByNo(ctx, tx, *no, false)
			if err != nil {
				return err
			}
			r.EmployeeNo, r.EmployeeName = e.EmployeeNo, e.EmployeeName
		}
		if at != nil {
			r.PunchTime = *at
		}
		if _, err = tx.ExecContext(ctx,
			s.d.sql(`UPDATE {attendance_records} SET {employee_no} = ?, {employee_name} = ?, {punch_time} = ?, {updated_at} = ? WHERE {record_id} = ?`),
			r.EmployeeNo, r.EmployeeName, s.toDB(r.PunchTime), s.now(), id); err != nil {
			return err
		}
		r, err = s.record(ctx, tx, id, false)
		return err
	})
	return r, err
}

func (s *store) deleteRecord(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, s.d.sql(`DELETE FROM {attendance_records} WHERE {record_id} = ?`), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errRecordNotFound
	}
	return nil
}
