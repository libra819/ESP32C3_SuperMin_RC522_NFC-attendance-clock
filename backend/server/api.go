package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxBodyBytes    = 16 << 10
	maxFieldLength  = 20 // employee_no 與 card_number 的欄位長度
	defaultPageSize = 50
	maxPageSize     = 500
	requestTimeout  = 10 * time.Second
)

type badRequest string

func (e badRequest) Error() string { return string(e) }

type api struct {
	store  *store
	apiKey [sha256.Size]byte
}

// newHandler 的 basePath 是 IIS 或反向代理轉送過來時帶有的路徑前綴，例如 "/api"。
func newHandler(s *store, apiKey, basePath string) http.Handler {
	a := &api{store: s, apiKey: sha256.Sum256([]byte(apiKey))}

	v1 := http.NewServeMux()
	v1.HandleFunc("GET "+basePath+"/v1/connection", a.getConnection)
	v1.HandleFunc("GET "+basePath+"/v1/employees", a.listEmployees)
	v1.HandleFunc("GET "+basePath+"/v1/employees/{employee_no}/card", a.getEmployeeCard)
	v1.HandleFunc("PUT "+basePath+"/v1/employees/{employee_no}/card", a.registerCard)
	v1.HandleFunc("DELETE "+basePath+"/v1/employees/{employee_no}/card", a.unregisterCard)
	v1.HandleFunc("GET "+basePath+"/v1/cards/{card_number}", a.getCard)
	v1.HandleFunc("GET "+basePath+"/v1/attendance", a.listRecords)
	v1.HandleFunc("POST "+basePath+"/v1/attendance", a.createRecord)
	v1.HandleFunc("GET "+basePath+"/v1/attendance/{record_id}", a.getRecord)
	v1.HandleFunc("PATCH "+basePath+"/v1/attendance/{record_id}", a.updateRecord)
	v1.HandleFunc("DELETE "+basePath+"/v1/attendance/{record_id}", a.deleteRecord)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", a.health) // 容器探針直接連線時使用
	if basePath != "" {
		root.HandleFunc("GET "+basePath+"/healthz", a.health)
	}
	root.Handle(basePath+"/v1/", a.authenticate(v1))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		root.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *api) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("X-API-Key")))
		if subtle.ConstantTimeCompare(got[:], a.apiKey[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "X-API-Key 無效或未提供"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	if err := a.store.db.PingContext(r.Context()); err != nil {
		slog.Error("資料庫無回應", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "資料庫無回應"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *api) getConnection(w http.ResponseWriter, r *http.Request) {
	info, err := a.store.connectionInfo(r.Context())
	respond(w, r, http.StatusOK, info, err)
}

// ---- 員工 ----

// listEmployees 未指定 limit 時回傳全部員工。
func (a *api) listEmployees(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var active *bool
	switch v := q.Get("is_active"); v {
	case "":
	case "true", "false":
		b := v == "true"
		active = &b
	default:
		writeError(w, r, badRequest("is_active 必須是 true 或 false"))
		return
	}
	limit, offset, err := parsePage(q, 0)
	if err != nil {
		writeError(w, r, err)
		return
	}
	items, total, err := a.store.listEmployees(r.Context(), active, limit, offset)
	respond(w, r, http.StatusOK, map[string]any{"items": items, "total": total}, err)
}

// ---- 卡號 ----

func (a *api) getEmployeeCard(w http.ResponseWriter, r *http.Request) {
	e, err := a.store.employeeByNo(r.Context(), a.store.db, r.PathValue("employee_no"), false)
	respond(w, r, http.StatusOK, e, err)
}

func (a *api) getCard(w http.ResponseWriter, r *http.Request) {
	card, err := parseCard(r.PathValue("card_number"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	e, err := a.store.employeeByCard(r.Context(), a.store.db, card)
	respond(w, r, http.StatusOK, e, err)
}

func (a *api) registerCard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CardNumber string `json:"card_number"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	card, err := parseCard(in.CardNumber)
	if err != nil {
		writeError(w, r, err)
		return
	}
	e, err := a.store.registerCard(r.Context(), r.PathValue("employee_no"), card)
	respond(w, r, http.StatusOK, e, err)
}

func (a *api) unregisterCard(w http.ResponseWriter, r *http.Request) {
	respond(w, r, http.StatusNoContent, nil, a.store.unregisterCard(r.Context(), r.PathValue("employee_no")))
}

// ---- 打卡紀錄 ----

func (a *api) listRecords(w http.ResponseWriter, r *http.Request) {
	f, err := a.parseFilter(r.URL.Query())
	if err != nil {
		writeError(w, r, err)
		return
	}
	items, total, err := a.store.listRecords(r.Context(), f)
	respond(w, r, http.StatusOK, map[string]any{
		"items": items, "total": total, "limit": f.Limit, "offset": f.Offset,
	}, err)
}

func (a *api) getRecord(w http.ResponseWriter, r *http.Request) {
	id, err := recordID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	rec, err := a.store.record(r.Context(), a.store.db, id, false)
	respond(w, r, http.StatusOK, rec, err)
}

func (a *api) createRecord(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CardNumber string  `json:"card_number"`
		EmployeeNo string  `json:"employee_no"`
		Status     string  `json:"status"`
		PunchTime  *string `json:"punch_time"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	if (in.CardNumber == "") == (in.EmployeeNo == "") {
		writeError(w, r, badRequest("card_number 與 employee_no 必須擇一提供"))
		return
	}
	card, no := "", ""
	var err error
	if in.CardNumber != "" {
		card, err = parseCard(in.CardNumber)
	} else {
		no, err = parseEmployeeNo(in.EmployeeNo)
	}
	if err == nil {
		err = checkStatus(in.Status)
	}
	at := time.Now()
	if err == nil && in.PunchTime != nil {
		at, err = a.parseTime("punch_time", *in.PunchTime)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	rec, err := a.store.createRecord(r.Context(), card, no, in.Status, at)
	if err == nil {
		// 相對路徑：即使反向代理移除了路徑前綴仍然正確
		w.Header().Set("Location", "attendance/"+strconv.FormatInt(rec.RecordID, 10))
	}
	respond(w, r, http.StatusCreated, rec, err)
}

func (a *api) updateRecord(w http.ResponseWriter, r *http.Request) {
	id, err := recordID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		EmployeeNo *string `json:"employee_no"`
		Status     *string `json:"status"`
		PunchTime  *string `json:"punch_time"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	if in.EmployeeNo == nil && in.Status == nil && in.PunchTime == nil {
		writeError(w, r, badRequest("請至少提供 employee_no、status 或 punch_time"))
		return
	}
	var no *string
	var at *time.Time
	if in.EmployeeNo != nil {
		v, err := parseEmployeeNo(*in.EmployeeNo)
		if err != nil {
			writeError(w, r, err)
			return
		}
		no = &v
	}
	if in.Status != nil {
		if err := checkStatus(*in.Status); err != nil {
			writeError(w, r, err)
			return
		}
	}
	if in.PunchTime != nil {
		v, err := a.parseTime("punch_time", *in.PunchTime)
		if err != nil {
			writeError(w, r, err)
			return
		}
		at = &v
	}
	rec, err := a.store.updateRecord(r.Context(), id, no, in.Status, at)
	respond(w, r, http.StatusOK, rec, err)
}

func (a *api) deleteRecord(w http.ResponseWriter, r *http.Request) {
	id, err := recordID(r)
	if err == nil {
		err = a.store.deleteRecord(r.Context(), id)
	}
	respond(w, r, http.StatusNoContent, nil, err)
}

// ---- 輸入解析 ----

var cardPattern = regexp.MustCompile(`^[0-9A-Z]+([-: ][0-9A-Z]+)*$`)

func parseCard(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) > maxFieldLength || !cardPattern.MatchString(s) {
		return "", badRequest("card_number 必須為 1～20 個字元的英數字，可用 -、: 或空白分隔")
	}
	return s, nil
}

func parseEmployeeNo(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxFieldLength {
		return "", badRequest("employee_no 必須為 1～20 個字元")
	}
	return s, nil
}

func checkStatus(s string) error {
	if _, ok := punchStatuses[s]; !ok {
		return badRequest("status 必須是 in（上班）、out（下班）、overtime_in（加班上班）或 overtime_out（加班下班）")
	}
	return nil
}

func recordID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("record_id"), 10, 64)
	if err != nil || id < 1 {
		return 0, badRequest("record_id 必須是正整數")
	}
	return id, nil
}

// parseTime 接受帶時區的 RFC 3339，或以 TIMEZONE 解讀的本地時間。
func (a *api) parseTime(field, s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateTime} {
		t, err := time.ParseInLocation(layout, s, a.store.loc)
		if err != nil {
			continue
		}
		if y := t.In(a.store.loc).Year(); y < 2000 || y > 2099 {
			return t, badRequest(field + " 的年份必須介於 2000～2099")
		}
		return t, nil
	}
	return time.Time{}, badRequest(field + " 格式錯誤，請使用 2026-01-31T08:30:00+08:00 或 2026-01-31 08:30:00")
}

func (a *api) parseFilter(q url.Values) (recordFilter, error) {
	f := recordFilter{EmployeeNo: strings.TrimSpace(q.Get("employee_no"))}
	var err error
	if v := q.Get("card_number"); v != "" {
		if f.CardNumber, err = parseCard(v); err != nil {
			return f, err
		}
	}
	if f.Status = q.Get("status"); f.Status != "" {
		if err := checkStatus(f.Status); err != nil {
			return f, err
		}
	}
	// 只給日期時，from 為當天零時，to 則包含當天整天。
	bound := func(field string, addDays int) (time.Time, error) {
		v := q.Get(field)
		if v == "" {
			return time.Time{}, nil
		}
		if d, err := time.ParseInLocation(time.DateOnly, v, a.store.loc); err == nil {
			return d.AddDate(0, 0, addDays), nil
		}
		return a.parseTime(field, v)
	}
	if f.From, err = bound("from", 0); err != nil {
		return f, err
	}
	if f.To, err = bound("to", 1); err != nil {
		return f, err
	}
	f.Limit, f.Offset, err = parsePage(q, defaultPageSize)
	return f, err
}

// parsePage 的 defaultLimit 為 0 表示未指定 limit 時不分頁。
func parsePage(q url.Values, defaultLimit int) (limit, offset int, err error) {
	limit = defaultLimit
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxPageSize {
			return 0, 0, badRequest("limit 必須介於 1～500")
		}
	}
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 {
			return 0, 0, badRequest("offset 必須是 0 以上的整數")
		}
		if limit == 0 {
			return 0, 0, badRequest("使用 offset 時必須同時提供 limit")
		}
	}
	return limit, offset, nil
}

func readJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return err
		}
		return badRequest("JSON 格式錯誤：" + err.Error())
	}
	if _, err := dec.Token(); err != io.EOF {
		return badRequest("請求內容只能包含一個 JSON 物件")
	}
	return nil
}

// ---- 回應 ----

func respond(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, body)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	if e, ok := errors.AsType[*alreadyPunchedError](err); ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": e.Error(), "code": "already_punched", "record": e.record,
		})
		return
	}
	status, msg := http.StatusInternalServerError, "伺服器內部錯誤"
	_, isBadRequest := errors.AsType[badRequest](err)
	_, isTooLarge := errors.AsType[*http.MaxBytesError](err)
	switch {
	case isBadRequest:
		status, msg = http.StatusBadRequest, err.Error()
	case isTooLarge:
		status, msg = http.StatusRequestEntityTooLarge, "請求內容過大"
	case errors.Is(err, errEmployeeNotFound), errors.Is(err, errCardNotFound), errors.Is(err, errRecordNotFound):
		status, msg = http.StatusNotFound, err.Error()
	case errors.Is(err, errCardTaken), errors.Is(err, errEmployeeInactive), errors.Is(err, errCardAmbiguous):
		status, msg = http.StatusConflict, err.Error()
	default:
		slog.Error("請求處理失敗", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("寫入回應失敗", "error", err)
	}
}
