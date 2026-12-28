package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/microsoft/go-mssqldb/msdsn"
	_ "github.com/microsoft/go-mssqldb/namedpipe" // LocalDB 需要
)

const testKey = "test-key-0123456789"

// 整合測試會在 DSN 指向的伺服器上建立獨立的暫時資料庫，結束後刪除，不會動到既有資料庫。
func TestMySQL(t *testing.T) { testDatabase(t, mysqlDialect, "TEST_MYSQL_DSN") }
func TestMSSQL(t *testing.T) { testDatabase(t, mssqlDialect, "TEST_MSSQL_DSN") }

func testDatabase(t *testing.T, d *dialect, dsnEnv string) {
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("未設定 %s", dsnEnv)
	}
	s := newTestStore(t, d, dsn)
	srv := httptest.NewServer(newHandler(s, testKey, "/api"))
	t.Cleanup(srv.Close)
	c := client{t, srv.URL}

	t.Run("回報實際連線", func(t *testing.T) {
		m := client{t, srv.URL}.want(200, "GET", "/api/v1/connection", "")
		if m["connection_name"] != "Test" || m["driver"] != d.label || !strings.HasPrefix(m["database"].(string), "nfc_test_") || m["version"] == "" {
			t.Fatalf("連線資訊錯誤：%v", m)
		}
	})
	t.Run("登記卡號", func(t *testing.T) { testCards(client{t, srv.URL}) })
	t.Run("取得所有員工", func(t *testing.T) { testEmployees(client{t, srv.URL}) })
	t.Run("打卡紀錄", func(t *testing.T) { testRecords(client{t, srv.URL}) })
	t.Run("8 小時內重複打卡", func(t *testing.T) { testDuplicates(client{t, srv.URL}) })
	t.Run("0.5 小時內重複打卡", func(t *testing.T) {
		half := *s
		half.duplicateWindow = 30 * time.Minute
		srv := httptest.NewServer(newHandler(&half, testKey, "/api"))
		defer srv.Close()
		c := client{t, srv.URL}
		punch := func(code int, at string) map[string]any {
			t.Helper()
			return c.want(code, "POST", "/api/v1/attendance", `{"employee_no":"C4","status":"in","punch_time":"2026-05-01 `+at+`"}`)
		}
		punch(201, "08:00:00")
		punch(409, "08:00:00") // 重送同一筆
		if r := punch(409, "08:29:59"); r["error"] != "並行測試已於 2026-05-01 08:00:00 打過上班卡，0.5 小時內不重複記錄" {
			t.Fatalf("訊息錯誤：%v", r)
		}
		punch(201, "08:30:00")
	})
	t.Run("升級前的紀錄狀態為 null", func(t *testing.T) {
		_, err := s.db.Exec(d.sql(`INSERT INTO {attendance_records} ({employee_no}, {employee_name}, {punch_time}) VALUES ('C2', 'old', '2026-05-01T08:00:00')`))
		if err != nil {
			t.Fatal(err)
		}
		c := client{t, srv.URL}
		items := c.want(200, "GET", "/api/v1/attendance?employee_no=C2", "")["items"].([]any)
		if r := items[0].(map[string]any); r["status"] != nil || r["status_name"] != nil {
			t.Fatalf("預期 null：%v", r)
		}
		c.want(201, "POST", "/api/v1/attendance", `{"employee_no":"C2","status":"in","punch_time":"2026-05-01 09:00:00"}`)
	})
	t.Run("同一人並行打卡只記錄一筆", func(t *testing.T) {
		if d == mysqlDialect && os.Getenv("TEST_MYSQL_NO_LOCKING") != "" {
			t.Skip("測試伺服器不支援資料列鎖定")
		}
		var wg sync.WaitGroup
		codes := make([]int, 8)
		for i := range codes {
			wg.Go(func() {
				codes[i], _ = client{t, srv.URL}.do("POST", "/api/v1/attendance", `{"employee_no":"C3","status":"in"}`)
			})
		}
		wg.Wait()
		slices.Sort(codes)
		if codes[0] != 201 || codes[1] != 409 || codes[7] != 409 {
			t.Fatalf("預期一個 201、其餘 409，實際為 %v", codes)
		}
	})
	t.Run("並行登記同一張卡只有一人成功", func(t *testing.T) {
		if d == mysqlDialect && os.Getenv("TEST_MYSQL_NO_LOCKING") != "" {
			t.Skip("測試伺服器不支援資料列鎖定")
		}
		var wg sync.WaitGroup
		codes := make([]int, 8)
		for i := range codes {
			wg.Go(func() {
				codes[i], _ = c.do("PUT", fmt.Sprintf("/api/v1/employees/C%d/card", i), `{"card_number":"CC-CC-CC-CC"}`)
			})
		}
		wg.Wait()
		slices.Sort(codes)
		if codes[0] != 200 || codes[1] != 409 || codes[7] != 409 {
			t.Fatalf("預期一個 200、其餘 409，實際為 %v", codes)
		}
	})
}

func testCards(c client) {
	// 登記、重複登記同一人（冪等）、換卡
	c.want(200, "PUT", "/api/v1/employees/A001/card", `{"card_number":"74-10-37-94"}`)
	c.want(200, "PUT", "/api/v1/employees/A001/card", `{"card_number":"74-10-37-94"}`)
	e := c.want(200, "GET", "/api/v1/cards/74103794", "")
	if e["employee_no"] != "A001" || e["employee_name"] != "王小明" || e["card_number"] != "74-10-37-94" {
		c.t.Fatalf("卡片查詢結果錯誤：%v", e)
	}
	// 同一張卡換個寫法仍視為重複
	c.want(409, "PUT", "/api/v1/employees/A002/card", `{"card_number":"74:10:37:94"}`)
	c.want(409, "PUT", "/api/v1/employees/OFF1/card", `{"card_number":"11-22-33-44"}`)
	c.want(404, "PUT", "/api/v1/employees/NOPE/card", `{"card_number":"11-22-33-44"}`)
	c.want(400, "PUT", "/api/v1/employees/A001/card", `{"card_number":"04-11-22-33-44-55-66-77"}`)
	c.want(400, "PUT", "/api/v1/employees/A001/card", `{"card_number":"' OR 1=1 --"}`)
	c.want(400, "PUT", "/api/v1/employees/A001/card", `{}`)
	// 解除後可登記給別人
	c.want(204, "DELETE", "/api/v1/employees/A001/card", "")
	if e := c.want(200, "GET", "/api/v1/employees/A001/card", ""); e["card_number"] != nil {
		c.t.Fatalf("卡號未解除：%v", e)
	}
	c.want(404, "GET", "/api/v1/cards/74-10-37-94", "")
	c.want(200, "PUT", "/api/v1/employees/A002/card", `{"card_number":"74-10-37-94"}`)
}

func testEmployees(c client) {
	list := func(q string) ([]map[string]any, int) {
		c.t.Helper()
		m := c.want(200, "GET", "/api/v1/employees"+q, "")
		items := []map[string]any{}
		for _, i := range m["items"].([]any) {
			items = append(items, i.(map[string]any))
		}
		return items, int(m["total"].(float64))
	}
	all, total := list("")
	byNo := map[string]map[string]any{}
	for i, e := range all {
		byNo[e["employee_no"].(string)] = e
		if len(e) != 4 {
			c.t.Fatalf("只應包含 4 個欄位：%v", e)
		}
		if i > 0 && all[i-1]["employee_no"].(string) >= e["employee_no"].(string) {
			c.t.Fatalf("未依員工編號排序：%v", all)
		}
	}
	if total != len(all) || byNo["A001"]["card_number"] != nil || byNo["A002"]["card_number"] != "74-10-37-94" ||
		byNo["A001"]["employee_name"] != "王小明" || byNo["A001"]["is_active"] != true || byNo["OFF1"]["is_active"] != false {
		c.t.Fatalf("員工清單錯誤：total=%d %v", total, all)
	}
	// 逐頁取得的結果與一次取得相同
	paged := []map[string]any{}
	for offset := 0; offset < total; offset += 3 {
		items, n := list(fmt.Sprintf("?limit=3&offset=%d", offset))
		if n != total {
			c.t.Fatalf("分頁的 total 錯誤：%d", n)
		}
		paged = append(paged, items...)
	}
	if fmt.Sprint(paged) != fmt.Sprint(all) {
		c.t.Fatalf("分頁結果不一致：%v", paged)
	}
	active, n := list("?is_active=true")
	inactive, m := list("?is_active=false")
	if n != len(active) || m != len(inactive) || m == 0 || n+m != total {
		c.t.Fatalf("在職篩選錯誤：%d + %d != %d", n, m, total)
	}
	for _, q := range []string{"?is_active=1", "?limit=0", "?limit=501", "?offset=1", "?limit=1&offset=-1"} {
		c.want(400, "GET", "/api/v1/employees"+q, "")
	}
}

func testRecords(c client) {
	// 刷卡
	r := c.want(201, "POST", "/api/v1/attendance", `{"card_number":"74103794","status":"in","punch_time":"2026-03-01T00:30:00Z"}`)
	if r["employee_no"] != "A002" || r["card_number"] != "74-10-37-94" || r["status"] != "in" || r["status_name"] != "上班" || r["punch_time"] != "2026-03-01T08:30:00+08:00" {
		c.t.Fatalf("刷卡紀錄錯誤：%v", r)
	}
	swipe := fmt.Sprintf("/api/v1/attendance/%v", r["record_id"])
	// 補打卡沒有卡號；未帶時間則使用現在時間
	r = c.want(201, "POST", "/api/v1/attendance", `{"employee_no":"A001","status":"out","punch_time":"2026-03-01 23:59:59"}`)
	if r["card_number"] != nil || r["punch_time"] != "2026-03-01T23:59:59+08:00" {
		c.t.Fatalf("補打卡紀錄錯誤：%v", r)
	}
	r = c.want(201, "POST", "/api/v1/attendance", `{"employee_no":"A001","status":"in"}`)
	for _, k := range []string{"punch_time", "created_at", "updated_at"} {
		at, err := time.Parse(time.RFC3339, r[k].(string))
		if err != nil || time.Since(at).Abs() > time.Minute {
			c.t.Fatalf("%s 不是現在時間：%v", k, r[k])
		}
	}
	c.want(404, "POST", "/api/v1/attendance", `{"card_number":"DE-AD-BE-EF","status":"in"}`)
	c.want(409, "POST", "/api/v1/attendance", `{"card_number":"0FF0FF","status":"in"}`)
	c.want(400, "POST", "/api/v1/attendance", `{}`)
	c.want(400, "POST", "/api/v1/attendance", `{"card_number":"74103794","employee_no":"A001","status":"in"}`)
	c.want(400, "POST", "/api/v1/attendance", `{"employee_no":"A001","status":"in","punch_time":"昨天"}`)
	c.want(400, "POST", "/api/v1/attendance", `{"employee_no":"A001"}`)
	c.want(400, "POST", "/api/v1/attendance", `{"employee_no":"A001","status":"上班"}`)
	c.want(400, "POST", "/api/v1/attendance", `{"employee_no":"A001","status":"in","typo":1}`)

	// 查詢：日期含當天整天、篩選、分頁
	list := func(total, count int, q string) map[string]any {
		c.t.Helper()
		m := c.want(200, "GET", "/api/v1/attendance?"+q, "")
		if int(m["total"].(float64)) != total || len(m["items"].([]any)) != count {
			c.t.Fatalf("查詢 %s 預期 total=%d、%d 筆，實際為 %v", q, total, count, m)
		}
		return m
	}
	list(2, 2, "from=2026-03-01&to=2026-03-01")
	list(0, 0, "to=2026-02-28")
	list(1, 1, "to=2026-03-01&employee_no=A001")
	list(1, 1, "card_number=74:10:37:94")
	list(1, 1, "from=2026-03-01T08:30:00%2B08:00&to=2026-03-01T23:59:59%2B08:00")
	list(1, 1, "status=out")
	c.want(400, "GET", "/api/v1/attendance?status=x", "")
	m := list(3, 1, "limit=1&offset=1")
	if at := m["items"].([]any)[0].(map[string]any)["punch_time"]; at != "2026-03-01T23:59:59+08:00" {
		c.t.Fatalf("排序或分頁錯誤：%v", at)
	}
	c.want(400, "GET", "/api/v1/attendance?limit=501", "")
	c.want(400, "GET", "/api/v1/attendance?from=abc", "")

	// 修改：只改時間、改員工（姓名跟著更新，原卡號保留）
	r = c.want(200, "PATCH", swipe, `{"punch_time":"2026-03-02T09:00:00+08:00"}`)
	if r["punch_time"] != "2026-03-02T09:00:00+08:00" || r["employee_no"] != "A002" {
		c.t.Fatalf("修改時間錯誤：%v", r)
	}
	r = c.want(200, "PATCH", swipe, `{"employee_no":"A001"}`)
	if r["employee_name"] != "王小明" || r["card_number"] != "74-10-37-94" || r["punch_time"] != "2026-03-02T09:00:00+08:00" {
		c.t.Fatalf("修改員工錯誤：%v", r)
	}
	if r = c.want(200, "PATCH", swipe, `{"status":"overtime_out"}`); r["status_name"] != "加班下班" || r["employee_no"] != "A001" {
		c.t.Fatalf("修改狀態錯誤：%v", r)
	}
	c.want(400, "PATCH", swipe, `{"status":"x"}`)
	c.want(400, "PATCH", swipe, `{}`)
	c.want(404, "PATCH", swipe, `{"employee_no":"NOPE"}`)
	c.want(404, "PATCH", "/api/v1/attendance/999999", `{"employee_no":"A001"}`)

	// 刪除
	c.want(204, "DELETE", swipe, "")
	c.want(404, "DELETE", swipe, "")
	c.want(404, "GET", swipe, "")
	c.want(400, "GET", "/api/v1/attendance/abc", "")
}

func testDuplicates(c client) {
	punch := func(code int, status, at string) map[string]any {
		c.t.Helper()
		return c.want(code, "POST", "/api/v1/attendance",
			fmt.Sprintf(`{"employee_no":"C0","status":%q,"punch_time":"2026-05-01 %s"}`, status, at))
	}
	first := punch(201, "in", "08:00:00")
	r := punch(409, "in", "15:59:59")
	prev, _ := r["record"].(map[string]any)
	if r["code"] != "already_punched" || prev["record_id"] != first["record_id"] || prev["status_name"] != "上班" ||
		r["error"] != "並行測試已於 2026-05-01 08:00:00 打過上班卡，8 小時內不重複記錄" {
		c.t.Fatalf("重複打卡回應錯誤：%v", r)
	}
	// 同一時間、其他狀態、其他員工、滿 8 小時
	punch(409, "in", "08:00:00")
	for _, s := range []string{"out", "overtime_in", "overtime_out"} {
		punch(201, s, "09:00:00")
	}
	c.want(201, "POST", "/api/v1/attendance", `{"employee_no":"C1","status":"in","punch_time":"2026-05-01 09:00:00"}`)
	punch(201, "in", "16:00:00")
	if m := c.want(200, "GET", "/api/v1/attendance?employee_no=C0", ""); m["total"] != 5.0 {
		c.t.Fatalf("重複打卡不應留下紀錄：%v", m)
	}
}

func TestAuthentication(t *testing.T) {
	h := newHandler(&store{}, testKey, "/api")
	for _, key := range []string{"", "wrong"} {
		req := httptest.NewRequest("GET", "/api/v1/attendance", nil)
		req.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("金鑰 %q 預期 401，實際 %d", key, w.Code)
		}
	}
}

func TestBuildDSN(t *testing.T) {
	const password = `p@ss:/?#&= 密碼`
	t.Setenv("DB_USER", "sa")
	t.Setenv("DB_PASSWORD", password)
	t.Setenv("DB_HOST", "db.example")

	m, err := mysql.ParseDSN(buildDSN(mysqlDialect))
	if err != nil || m.Passwd != password || m.Addr != "db.example:3306" || m.DBName != "BTMS" {
		t.Errorf("MySQL DSN 錯誤：%+v %v", m, err)
	}
	s, err := msdsn.Parse(buildDSN(mssqlDialect))
	if err != nil || s.Password != password || s.Host != "db.example" || s.Port != 1433 || s.Database != "BTMS" {
		t.Errorf("SQL Server DSN 錯誤：%+v %v", s, err)
	}
}

func TestConnectionName(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("ConnectionStrings__BtmsMySql", `Server=my.example;Port=3307;Database=BTMS;User=app;Password="a;b""c=d";SslMode=None;CharSet=utf8mb4`)
	t.Setenv("ConnectionStrings__BtmsSqlSrv", `Server=ms.example,1444;Database=BTMS;User Id=app;Password=p@ss/w=d;Encrypt=True;TrustServerCertificate=True`)
	t.Setenv("ConnectionStrings__BtmsSqlSrv_ProviderName", "sqlsrv")

	t.Setenv("DB_CONNECTION_NAME", "BtmsMySql")
	c, err := loadConnection()
	if err != nil || c.Dialect != mysqlDialect {
		t.Fatalf("%+v %v", c.Dialect, err)
	}
	m, err := mysql.ParseDSN(c.DSN)
	if err != nil || m.Addr != "my.example:3307" || m.DBName != "BTMS" || m.User != "app" || m.Passwd != `a;b"c=d` || m.TLSConfig != "false" {
		t.Errorf("MySQL 連線字串解析錯誤：%+v %v", m, err)
	}

	// 名稱不分大小寫；ProviderName 優先於 DB_DRIVER
	t.Setenv("DB_CONNECTION_NAME", "btmssqlsrv")
	c, err = loadConnection()
	if err != nil || c.Dialect != mssqlDialect {
		t.Fatalf("%+v %v", c.Dialect, err)
	}
	s, err := msdsn.Parse(c.DSN)
	if err != nil || s.Host != "ms.example" || s.Port != 1444 || s.Database != "BTMS" || s.Password != "p@ss/w=d" {
		t.Errorf("SQL Server 連線字串解析錯誤：%+v %v", s, err)
	}

	t.Setenv("DB_CONNECTION_NAME", "Missing")
	if _, err := loadConnection(); err == nil || !strings.Contains(err.Error(), "ConnectionStrings__Missing") {
		t.Errorf("預期指出缺少的連線字串，實際為 %v", err)
	}
	for _, bad := range []string{"Server=x;Database=y", `Server=x;Password="secret`, "secret", "Server=x;Database=y;User=z;SslMode=secret2"} {
		t.Setenv("ConnectionStrings__Bad", bad)
		t.Setenv("DB_CONNECTION_NAME", "Bad")
		if _, err := loadConnection(); err == nil || strings.Contains(err.Error(), `secret"`) {
			t.Errorf("%q：預期不洩漏內容的錯誤，實際為 %v", bad, err)
		}
	}
}

func TestBasePath(t *testing.T) {
	for in, want := range map[string]string{"/": "", "api": "/api", "/api/": "/api", "/a/b": "/a/b"} {
		base, err := parseBasePath(in)
		if err != nil || base != want {
			t.Errorf("parseBasePath(%q) = %q, %v", in, base, err)
		}
		// 未帶金鑰：路徑正確回 401，不存在回 404
		h := newHandler(&store{}, testKey, base)
		for path, code := range map[string]int{want + "/v1/attendance": 401, "/other/v1/attendance": 404} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != code {
				t.Errorf("前綴 %q 的 %s 預期 %d，實際 %d", want, path, code, w.Code)
			}
		}
	}
	for _, bad := range []string{"/a b", "/{x}", "/a//b"} {
		if _, err := parseBasePath(bad); err == nil {
			t.Errorf("parseBasePath(%q) 應該失敗", bad)
		}
	}
}

func TestParseDuplicateHours(t *testing.T) {
	if got, err := parseDuplicateHours(defaultDuplicateHours); err != nil || got != 30*time.Minute {
		t.Errorf("預設值錯誤：%v %v", got, err)
	}
	for in, want := range map[string]time.Duration{
		"8": 8 * time.Hour, "0.5": 30 * time.Minute, " 1.25 ": 75 * time.Minute, "24": 24 * time.Hour,
	} {
		if got, err := parseDuplicateHours(in); err != nil || got != want {
			t.Errorf("parseDuplicateHours(%q) = %v %v，預期 %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-1", "24.1", "0,5", "abc", "NaN", "Inf", "1e-9"} {
		if got, err := parseDuplicateHours(bad); err == nil {
			t.Errorf("parseDuplicateHours(%q) 應該失敗，實際 %v", bad, got)
		}
	}
}

func TestListenAddr(t *testing.T) {
	t.Setenv("LISTEN_ADDR", ":9000")
	if got := listenAddr(); got != ":9000" {
		t.Error(got)
	}
	t.Setenv("ASPNETCORE_PORT", "23456")
	if got := listenAddr(); got != "127.0.0.1:23456" {
		t.Error(got)
	}
}

// ---- 測試工具 ----

type client struct {
	t    *testing.T
	base string
}

func (c client) do(method, path, body string) (int, map[string]any) {
	req, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Error(err)
		return 0, nil
	}
	req.Header.Set("X-API-Key", testKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Error(err)
		return 0, nil
	}
	defer res.Body.Close()
	var out map[string]any
	if res.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			c.t.Error(err)
		}
	}
	return res.StatusCode, out
}

func (c client) want(status int, method, path, body string) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != status {
		c.t.Fatalf("%s %s %s：預期 %d，實際 %d %v", method, path, body, status, got, out)
	}
	return out
}

func newTestStore(t *testing.T, d *dialect, dsn string) *store {
	t.Helper()
	name := fmt.Sprintf("nfc_test_%d", time.Now().UnixNano())
	admin, err := sql.Open(d.driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if d == mssqlDialect {
			admin.Exec("ALTER DATABASE " + name + " SET SINGLE_USER WITH ROLLBACK IMMEDIATE")
		}
		if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
			t.Errorf("無法刪除測試資料庫 %s：%v", name, err)
		}
	})

	var schema []string
	if d == mssqlDialect {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("database", name)
		u.RawQuery = q.Encode()
		dsn = u.String()
		b, err := os.ReadFile("testdata/mssql_schema.sql")
		if err != nil {
			t.Fatal(err)
		}
		schema = []string{string(b)}
	} else {
		c, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		c.DBName = name
		dsn = c.FormatDSN()
		// 只取匯出檔中的 CREATE TABLE，絕不執行其中的 DROP DATABASE。
		b, err := os.ReadFile("../SQL/mysql/employee.sql")
		if err != nil {
			t.Fatal(err)
		}
		schema = regexp.MustCompile(`(?s)CREATE TABLE .*?;\r?\n`).FindAllString(string(b), -1)
		slices.Reverse(schema) // employees 必須先於參照它的 attendance_records
	}

	setup, err := sql.Open(d.driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer setup.Close()
	for _, stmt := range schema {
		if _, err := setup.Exec(stmt); err != nil {
			t.Fatalf("建立資料表失敗：%v\n%s", err, stmt)
		}
	}

	db, err := openDB(t.Context(), d, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	add := func(no, name string, active bool, card any) {
		t.Helper()
		_, err := db.Exec(d.sql(`INSERT INTO {employees} ({employee_no}, {employee_name}, {department_id}, {email}, {password_hash}, {is_active}, {card_number}) VALUES (?, ?, 1, ?, 'x', ?, ?)`),
			no, name, no+"@example.com", active, card)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("A001", "王小明", true, nil)
	add("A002", "陳美麗", true, nil)
	add("OFF1", "離職員工", false, "0F-F0-FF")
	for i := range 8 {
		add(fmt.Sprintf("C%d", i), "並行測試", true, nil)
	}
	loc, err := time.LoadLocation("Asia/Taipei")
	if err != nil {
		t.Fatal(err)
	}
	return &store{db: db, d: d, loc: loc, name: "Test", duplicateWindow: 8 * time.Hour}
}
