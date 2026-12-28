# 打卡鐘後端

以 Go 撰寫的 HTTP API，用來登記員工卡號與管理打卡紀錄。同一支程式支援 MySQL／MariaDB 與 SQL Server，由[連線字串名稱](#選擇資料庫)決定。可作為既有員工管理系統的附帶服務放在 IIS 的 `/api` 下，也可以用 Docker、Kubernetes 單獨執行，或放在 nginx 後面。

資料表結構見 [`../SQL`](../SQL)。程式不會建立或修改資料表，啟動時會檢查所需欄位是否存在。

- 既有資料庫必須先執行一次 `add_attendance_status.sql`（[MySQL/MariaDB](../SQL/mysql/add_attendance_status.sql)、[SQL Server](../SQL/mssql/add_attendance_status.sql)）加入打卡狀態欄位，否則程式會拒絕啟動。腳本會保留原有資料。
- SQL Server 的 `AttendanceRecords.RecordId` 必須是 `IDENTITY` 欄位，否則程式會拒絕啟動。
- `../SQL/mssql/employee.sql` 是 HeidiSQL 匯出檔，語法無法直接在 SQL Server 執行，也沒有標示 `IDENTITY`；可執行的寫法可參考 [`testdata/mssql_schema.sql`](testdata/mssql_schema.sql)（僅含本程式用到的欄位）。
- `../SQL/mysql/employee.sql` 開頭有 `DROP DATABASE`，匯入會刪除既有的 `BTMS` 資料庫。

## 啟動

需要 Go 1.27 以上。將 `.env.example` 複製成 `.env` 並填入設定，然後在本資料夾執行：

```powershell
go run .
```

編譯成執行檔：

```powershell
go build -o nfc-attendance-server.exe .
```

## 環境變數

程式會讀取工作目錄下的 `.env`；同名的系統環境變數優先。`.env` 含有密碼與金鑰，已列入 `.gitignore`，也不會放進 Docker 映像。

| 變數 | 預設值 | 說明 |
| --- | --- | --- |
| `API_KEY` | 無，必填 | API 金鑰，至少 16 個字元 |
| `LISTEN_ADDR` | `:8080` | 監聽位址。在 IIS 下會忽略，改用 IIS 指派的埠並只接受本機連線 |
| `BASE_PATH` | `/api` | 路徑前綴；代理會移除前綴時設為 `/` |
| `TIMEZONE` | `Asia/Taipei` | 資料庫時間欄位所使用的時區 |
| `DUPLICATE_HOURS` | `0.5` | 幾小時內重複打相同狀態的卡不再記錄。可用小數，`0.5` 代表 30 分鐘；必須大於 0、最多 24，否則程式會拒絕啟動 |
| `DB_CONNECTION_NAME` | 空白 | 要使用的連線字串名稱 |
| `ConnectionStrings__<名稱>` | 無 | 連線字串 |
| `ConnectionStrings__<名稱>_ProviderName` | `DB_DRIVER` 的值 | 該連線的資料庫類型 |
| `DB_DRIVER` | 無 | 資料庫類型：`mysql`、`mariadb` 或 `sqlsrv`（`mssql`、`sqlserver` 同義） |

以下只在 `DB_CONNECTION_NAME` 空白時使用：

| 變數 | 預設值 | 說明 |
| --- | --- | --- |
| `DB_HOST` | `127.0.0.1` | 資料庫主機 |
| `DB_PORT` | `3306` 或 `1433` | 依資料庫類型決定 |
| `DB_NAME` | `BTMS` | 資料庫名稱 |
| `DB_USER`、`DB_PASSWORD` | 無 | 帳號與密碼，帳號必填 |
| `DB_TLS` | `false` | MySQL/MariaDB 加密：`false`、`true`、`skip-verify`、`preferred` |
| `DB_ENCRYPT` | `true` | SQL Server 加密 |
| `DB_TRUST_SERVER_CERTIFICATE` | `false` | SQL Server 使用自簽憑證時設為 `true` |

### 選擇資料庫

可同時寫好多組連線字串，再用 `DB_CONNECTION_NAME` 指定要用哪一組。切換資料庫只需改這一行並重新啟動：

```ini
DB_CONNECTION_NAME=BtmsSqlSrv

ConnectionStrings__BtmsSqlSrv=Server=127.0.0.1,1433;Database=BTMS;User Id=帳號;Password=密碼;Encrypt=True;TrustServerCertificate=True
ConnectionStrings__BtmsSqlSrv_ProviderName=sqlsrv

ConnectionStrings__BtmsMySql=Server=127.0.0.1;Port=3306;Database=BTMS;User=帳號;Password=密碼;SslMode=Preferred
ConnectionStrings__BtmsMySql_ProviderName=mariadb
```

- 名稱可自訂，不分大小寫。變數命名與 .NET 的 `ConnectionStrings` 相同，內容也使用 .NET 格式。
- 密碼含有分號時，用雙引號包住：`Password="a;b"`。
- 指定的名稱沒有對應的連線字串時，程式會拒絕啟動，不會改連其他資料庫。

確認目前連到哪個資料庫：

- 啟動紀錄會列出 `connection_name`、`driver`、`database` 與 `version`。
- `GET /api/v1/connection` 會向資料庫查詢後回傳：

```json
{"connection_name": "BtmsSqlSrv", "driver": "sqlsrv", "database": "BTMS", "version": "16.0.4250.1"}
```

## 部署

### IIS 的 /api

伺服器需安裝 ASP.NET Core Hosting Bundle（提供 `AspNetCoreModuleV2`，執行 ASP.NET Core 網站的主機通常已安裝），不需安裝 Go。

1. 建立資料夾，放入 `nfc-attendance-server.exe`、`.env` 與 [`deploy/web.config`](deploy/web.config)。
2. 在 IIS 管理員的員工管理系統網站上選「新增應用程式」，別名填 `api`，路徑選上述資料夾，並指定**獨立的應用程式集區**。
3. 確認集區帳號（`IIS AppPool\集區名稱`）能讀取及執行該資料夾，並移除其他一般使用者對 `.env` 的讀取權限。
4. 開啟 `https://你的網站/api/healthz`，應看到 `{"status":"ok"}`。

注意：`/api` 應用程式會接管該網站所有 `/api` 開頭的網址。如果員工管理系統本身已有 `/api/...`，請將別名改成其他名稱，例如 `nfc-api`，並設定 `BASE_PATH=/nfc-api`。

修改 `.env` 後需回收應用程式集區。啟動失敗時，將 `web.config` 的 `stdoutLogEnabled` 改為 `true` 並建立可寫入的 `logs` 資料夾，即可查看原因。

### Docker

```powershell
docker build -t nfc-attendance-server .
```

```powershell
docker run -d --name nfc-attendance-server --restart unless-stopped -p 8080:8080 --env-file .env nfc-attendance-server
```

容器內的 `127.0.0.1` 是容器自己，連線字串的 `Server` 要填資料庫主機的 IP 或名稱。`.env` 的值不可加引號包住整個值，否則 Docker 會把引號當成內容。

### Kubernetes

設定放在 Secret，從 `.env` 建立：

```powershell
kubectl create secret generic nfc-attendance-server --from-env-file=.env
```

將 [`deploy/k8s.yaml`](deploy/k8s.yaml) 的 `image` 換成自己的映像位置後套用：

```powershell
kubectl apply -f deploy/k8s.yaml
```

範例包含 Deployment、Service 與 `/api` 的 Ingress，Ingress 的網域、TLS 與 `ingressClassName` 請依叢集補上。容器探針使用不帶前綴的 `/healthz`。

### nginx 反向代理

[`deploy/nginx.conf`](deploy/nginx.conf) 是同時接受 http 與 https 的範例，加密由 nginx 處理，後端仍以 HTTP 執行。已有 `server` 區塊時，只需放入其中的 `location /api/`。http 會以明文傳送 `X-API-Key`，請只在內部網路使用。`BASE_PATH` 必須與 `proxy_pass` 的寫法一致：

| `proxy_pass` | 服務收到的路徑 | `BASE_PATH` |
| --- | --- | --- |
| `http://127.0.0.1:8080` | `/api/v1/...` | `/api`（預設） |
| `http://127.0.0.1:8080/` | `/v1/...` | `/` |

## 權限與安全

資料庫帳號只需要 `employees` 的 SELECT、UPDATE，以及 `attendance_records` 的 SELECT、INSERT、UPDATE、DELETE 權限。

服務本身是 HTTP，沒有加密。若要跨越不可信任的網路，請由 IIS、nginx 或 Ingress 提供 HTTPS。

## API

以下路徑以 `BASE_PATH=/api` 為例。除了 `healthz`，所有請求都必須帶 `X-API-Key` 標頭。內容為 JSON；錯誤回應為 `{"error":"說明"}`。

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/healthz`、`GET /healthz` | 檢查服務與資料庫連線 |
| `GET /api/v1/connection` | 查詢目前連到哪個資料庫 |
| `GET /api/v1/employees` | 取得所有員工的編號、姓名、卡號與在職狀態 |
| `PUT /api/v1/employees/{員工編號}/card` | 登記或更換卡號 |
| `GET /api/v1/employees/{員工編號}/card` | 查詢員工目前的卡號 |
| `DELETE /api/v1/employees/{員工編號}/card` | 解除卡號 |
| `GET /api/v1/cards/{卡號}` | 以卡號查詢員工 |
| `POST /api/v1/attendance` | 新增打卡紀錄 |
| `GET /api/v1/attendance` | 查詢打卡紀錄 |
| `GET /api/v1/attendance/{紀錄編號}` | 查詢單筆 |
| `PATCH /api/v1/attendance/{紀錄編號}` | 修改員工、狀態或打卡時間 |
| `DELETE /api/v1/attendance/{紀錄編號}` | 永久刪除 |

| 狀態碼 | 意義 |
| --- | --- |
| 400 | 參數或 JSON 格式錯誤 |
| 401 | API 金鑰錯誤 |
| 404 | 找不到員工、卡片或紀錄 |
| 409 | 卡片已屬於其他員工、員工已停用，或 `DUPLICATE_HOURS`（預設 0.5 小時）內已打過相同狀態的卡 |

### 取得所有員工

```
GET /api/v1/employees
```

```json
{
  "items": [
    {"employee_no": "A001", "employee_name": "王小明", "card_number": "74-10-37-94", "is_active": true},
    {"employee_no": "A002", "employee_name": "陳美麗", "card_number": null, "is_active": true}
  ],
  "total": 2
}
```

- 預設回傳全部員工（含停用），依員工編號排序；未登記卡片時 `card_number` 為 `null`。
- `is_active=true` 或 `false` 可篩選在職狀態。
- 加上 `limit`（1～500）與 `offset` 可分頁，`total` 為符合條件的總人數。打卡鐘韌體 v2.0.1 以此分頁下載。
- 只回傳這四個欄位，不含身分證字號、聯絡方式、密碼雜湊等資料。

### 登記卡號

```
PUT /api/v1/employees/A001/card
{"card_number": "74-10-37-94"}
```

- 卡號存成大寫並保留分隔符號。
- 比對時忽略 `-`、`:` 與空白，所以 `74-10-37-94` 與 `74103794` 是同一張卡。
- 欄位上限 20 個字元，剛好容納含分隔符號的 7 bytes UID；10 bytes UID 必須去掉分隔符號再送。
- 卡片已屬於他人時回傳 409，須先解除原本的登記。
- 登記與解除時，`updated_by` 會寫入 `nfc-api`。

### 打卡狀態

| `status` | `status_name` |
| --- | --- |
| `in` | 上班 |
| `out` | 下班 |
| `overtime_in` | 加班上班 |
| `overtime_out` | 加班下班 |

代碼與打卡鐘韌體的模式名稱相同。加入此欄位前的舊紀錄，兩個值都是 `null`。

### 新增打卡紀錄

`status` 必填；`card_number` 與 `employee_no` 必須擇一：

```
POST /api/v1/attendance
{"card_number": "74-10-37-94", "status": "in"}
```

```
POST /api/v1/attendance
{"employee_no": "A001", "status": "in", "punch_time": "2026-03-01 08:30:00"}
```

- 用 `card_number` 是刷卡，停用的員工會被拒絕。
- 用 `employee_no` 是補打卡，紀錄的卡號為 `null`，停用的員工也能補登。
- `punch_time` 可省略，預設為伺服器現在時間。沒有時區的時間以 `TIMEZONE` 解讀。

同一位員工在打卡時間往前 `DUPLICATE_HOURS`（預設 0.5 小時）內已有相同狀態的紀錄時，不會新增，並回傳 409 與先前那筆紀錄：

```json
{
  "code": "already_punched",
  "error": "王小明已於 2026-03-01 08:30:00 打過上班卡，0.5 小時內不重複記錄",
  "record": {"record_id": 123, "employee_no": "A001", "status": "in", "status_name": "上班", "punch_time": "2026-03-01T08:30:00+08:00"}
}
```

- `record` 的欄位與查詢單筆相同，上例有省略。其他原因的 409 沒有 `code`，可藉此區分。
- 時數從 `punch_time` 往前算，補打卡也適用；滿設定的時數即可再次打卡。
- 狀態為 `null` 的舊紀錄不列入檢查。

### 查詢打卡紀錄

```
GET /api/v1/attendance?employee_no=A001&from=2026-03-01&to=2026-03-31&limit=50&offset=0
```

參數都可省略，另可用 `card_number`、`status` 篩選。`from` 與 `to` 只給日期時包含當天整天；`to` 帶時間時不包含該時刻。結果由新到舊排列，`limit` 預設 50、上限 500。

### 修改打卡紀錄

`employee_no`、`status` 與 `punch_time` 至少提供一項。修改時不檢查重複紀錄。更換員工時姓名會一併更新，卡號保留原本刷卡的紀錄。

```
PATCH /api/v1/attendance/123
{"punch_time": "2026-03-01T08:25:00+08:00"}
```

### PowerShell 範例

```powershell
$api = @{ Headers = @{ "X-API-Key" = "你的金鑰" }; ContentType = "application/json" }
Invoke-RestMethod http://localhost:8080/api/v1/employees/A001/card -Method Put -Body '{"card_number":"74-10-37-94"}' @api
Invoke-RestMethod http://localhost:8080/api/v1/attendance -Method Post -Body '{"card_number":"74-10-37-94","status":"in"}' @api
```

## 測試

```powershell
go test ./...
```

未設定連線時會略過資料庫測試。設定 `TEST_MYSQL_DSN`（如 `root:密碼@tcp(127.0.0.1:3306)/`）或 `TEST_MSSQL_DSN`（如 `sqlserver://sa:密碼@127.0.0.1:1433`）後，測試會建立名為 `nfc_test_*` 的暫時資料庫並在結束時刪除，帳號需要建立資料庫的權限。
