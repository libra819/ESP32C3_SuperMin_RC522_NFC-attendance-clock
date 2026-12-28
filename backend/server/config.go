package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

const (
	minAPIKeyLength       = 16
	defaultDuplicateHours = "0.5"
)

type config struct {
	ListenAddr string
	BasePath   string // "" 或 "/api"
	APIKey     string
	Connection connection
	Location   *time.Location
	// DuplicateWindow 內同一員工、同一狀態只記錄一次
	DuplicateWindow time.Duration
}

// loadDotEnv 讀取 KEY=VALUE 格式的檔案；已存在的環境變數優先，檔案不存在則略過。
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("%s 第 %d 行不是 KEY=VALUE 格式", path, n)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func loadConfig() (config, error) {
	cfg := config{ListenAddr: listenAddr(), APIKey: os.Getenv("API_KEY")}
	if len(cfg.APIKey) < minAPIKeyLength {
		return cfg, fmt.Errorf("必須設定 API_KEY，且至少 %d 個字元", minAPIKeyLength)
	}

	var err error
	if cfg.BasePath, err = parseBasePath(env("BASE_PATH", "/api")); err != nil {
		return cfg, err
	}
	if cfg.Location, err = time.LoadLocation(env("TIMEZONE", "Asia/Taipei")); err != nil {
		return cfg, fmt.Errorf("TIMEZONE 無效：%w", err)
	}
	if cfg.DuplicateWindow, err = parseDuplicateHours(env("DUPLICATE_HOURS", defaultDuplicateHours)); err != nil {
		return cfg, err
	}
	cfg.Connection, err = loadConnection()
	return cfg, err
}

// parseDuplicateHours 接受小數，例如 0.5 代表 30 分鐘。
// 不可為 0：打卡鐘重送同一筆紀錄時，靠這項檢查避免重複記錄。
func parseDuplicateHours(s string) (time.Duration, error) {
	hours, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	window := time.Duration(0)
	if err == nil && hours > 0 && hours <= 24 {
		window = time.Duration(hours * float64(time.Hour))
	}
	if window < time.Second {
		return 0, fmt.Errorf("DUPLICATE_HOURS 無效：%q，必須是大於 0、最多 24 的小時數，例如 0.5", s)
	}
	return window, nil
}

// listenAddr 在 IIS 下使用模組指派的埠，且只接受本機連線；其他環境使用 LISTEN_ADDR。
func listenAddr() string {
	for _, key := range []string{"ASPNETCORE_PORT", "HTTP_PLATFORM_PORT"} {
		if port := os.Getenv(key); port != "" {
			return net.JoinHostPort("127.0.0.1", port)
		}
	}
	return env("LISTEN_ADDR", ":8080")
}

var basePathPattern = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*$`)

// parseBasePath 將 "/"、"api"、"/api/" 等寫法統一為 "" 或 "/api"。
func parseBasePath(s string) (string, error) {
	if s = strings.Trim(s, "/"); s != "" {
		s = "/" + s
	}
	if !basePathPattern.MatchString(s) {
		return "", fmt.Errorf("BASE_PATH 無效：%q", s)
	}
	return s, nil
}

// connection 是目前選用的資料庫連線。
type connection struct {
	Name    string // DB_CONNECTION_NAME；使用 DB_HOST 等個別設定時為空
	Dialect *dialect
	DSN     string
}

const connectionPrefix = "ConnectionStrings__"

// loadConnection 依 DB_CONNECTION_NAME 選擇 ConnectionStrings__<名稱>（與 .NET 的命名相同）；
// 未設定名稱時，改用 DB_HOST、DB_USER 等個別設定。
func loadConnection() (connection, error) {
	c := connection{Name: strings.TrimSpace(os.Getenv("DB_CONNECTION_NAME"))}
	var err error
	if c.Name == "" {
		if c.Dialect, err = dialectFor(os.Getenv("DB_DRIVER")); err != nil {
			return c, err
		}
		if os.Getenv("DB_USER") == "" {
			return c, errors.New("必須設定 DB_CONNECTION_NAME，或設定 DB_USER 等個別連線設定")
		}
		c.DSN = buildDSN(c.Dialect)
		return c, nil
	}

	raw := envFold(connectionPrefix + c.Name)
	if raw == "" {
		return c, fmt.Errorf("DB_CONNECTION_NAME 為 %q，但沒有設定 %s%s", c.Name, connectionPrefix, c.Name)
	}
	driver := envFold(connectionPrefix + c.Name + "_ProviderName")
	if driver == "" {
		driver = os.Getenv("DB_DRIVER")
	}
	if c.Dialect, err = dialectFor(driver); err != nil {
		return c, fmt.Errorf("連線 %q：%w", c.Name, err)
	}
	c.DSN = raw
	if c.Dialect == mysqlDialect {
		if c.DSN, err = mysqlDSN(raw); err != nil {
			return c, fmt.Errorf("連線字串 %q 無效：%w", c.Name, err)
		}
	}
	return c, nil
}

// envFold 讀取環境變數，名稱不分大小寫（與 .NET 設定一致，Linux 上也適用）。
func envFold(key string) string {
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// mysqlDSN 接受 .NET 格式（Server=...;Database=...）或 Go 驅動格式（user:pass@tcp(host)/db）。
// SQL Server 的 .NET 格式由驅動程式直接支援，不需轉換。
func mysqlDSN(raw string) (string, error) {
	if first, _, _ := strings.Cut(raw, "="); strings.ContainsAny(first, "@/") {
		_, err := mysql.ParseDSN(raw)
		return raw, err
	}
	pairs, err := parseConnectionString(raw)
	if err != nil {
		return "", err
	}
	c := mysql.NewConfig()
	c.Net = "tcp"
	host, port, sslMode := "", mysqlDialect.defaultPort, "preferred"
	for key, value := range pairs {
		switch key {
		case "server", "host", "data source", "datasource", "address":
			host = value
		case "port":
			port = value
		case "database", "initial catalog":
			c.DBName = value
		case "user", "user id", "userid", "uid", "username", "user name":
			c.User = value
		case "password", "pwd":
			c.Passwd = value
		case "sslmode", "ssl mode", "ssl-mode":
			sslMode = value
		}
	}
	if host == "" || c.User == "" || c.DBName == "" {
		return "", errors.New("必須包含 Server、Database 與 User")
	}
	c.Addr = net.JoinHostPort(host, port)
	switch strings.ToLower(sslMode) {
	case "none", "disabled":
		c.TLSConfig = "false"
	case "preferred":
		c.TLSConfig = "preferred"
	case "required":
		c.TLSConfig = "skip-verify" // 加密但不驗證憑證，與 .NET 驅動的定義相同
	case "verifyca", "verifyfull":
		c.TLSConfig = "true"
	default:
		return "", fmt.Errorf("不支援的 SslMode：%q", sslMode)
	}
	return c.FormatDSN(), nil
}

// parseConnectionString 解析 key=value;key="va;lue" 格式；鍵名轉為小寫。
// 錯誤訊息不可包含內容，因為其中有密碼。
func parseConnectionString(s string) (map[string]string, error) {
	out := map[string]string{}
	for {
		s = strings.TrimLeft(s, "; \t")
		if s == "" {
			return out, nil
		}
		key, rest, ok := strings.Cut(s, "=")
		if !ok {
			return nil, errors.New("格式必須為 名稱=值;名稱=值")
		}
		key, rest = strings.ToLower(strings.TrimSpace(key)), strings.TrimLeft(rest, " \t")

		if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
			var value string
			value, s, _ = strings.Cut(rest, ";")
			out[key] = strings.TrimSpace(value)
			continue
		}
		// 引號內連續兩個引號代表一個引號字元
		quote, value := rest[:1], ""
		for rest = rest[1:]; ; {
			part, after, closed := strings.Cut(rest, quote)
			if !closed {
				return nil, errors.New("引號沒有成對")
			}
			value += part
			if rest = after; !strings.HasPrefix(rest, quote) {
				break
			}
			value, rest = value+quote, rest[1:]
		}
		if rest = strings.TrimLeft(rest, " \t"); rest != "" && rest[0] != ';' {
			return nil, errors.New("引號後只能接分號")
		}
		out[key], s = value, rest
	}
}

func buildDSN(d *dialect) string {
	addr := net.JoinHostPort(env("DB_HOST", "127.0.0.1"), env("DB_PORT", d.defaultPort))
	user, password, name := os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD"), env("DB_NAME", "BTMS")

	if d == mssqlDialect {
		q := url.Values{}
		q.Set("database", name)
		q.Set("encrypt", env("DB_ENCRYPT", "true"))
		q.Set("TrustServerCertificate", env("DB_TRUST_SERVER_CERTIFICATE", "false"))
		u := url.URL{Scheme: "sqlserver", User: url.UserPassword(user, password), Host: addr, RawQuery: q.Encode()}
		return u.String()
	}

	c := mysql.NewConfig()
	c.User, c.Passwd, c.Net, c.Addr, c.DBName = user, password, "tcp", addr, name
	c.TLSConfig = env("DB_TLS", "false")
	return c.FormatDSN()
}
