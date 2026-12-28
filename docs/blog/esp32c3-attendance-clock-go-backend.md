---
title: 用 Go 幫 NFC 打卡鐘接上後端：雙資料庫、離線補傳與 https 憑證
slug: esp32c3-attendance-clock-go-backend
date: 2026-12-23
author: libra Chen
category: 筆記
domains: [IoT, 後端]
tags: [Go, ESP32-C3, ESPHome, SQL Server, MySQL, IIS, nginx]
summary: 用 Go 寫一支同時支援 MySQL 與 SQL Server 的打卡 API，再讓 ESP32-C3 打卡鐘連上它，記錄重複打卡、離線補傳、開機同步員工和自簽憑證的處理方式。
---

[上一篇](https://nolibra.com/blog/esp32c3-supermini-attendance-clock)把 shihkefa 的[四按鍵 NFC 打卡鐘](https://github.com/shihkefa/ESP32C3_RC522_NFC-attendance-clock)搬到 ESP32-C3 SuperMini，打卡鐘已經能自己運作，但資料也只存在它自己身上。公司本來就有員工管理系統，員工資料在 SQL Server 裡，總不能每個月再從打卡鐘匯出 Excel 對一次。

所以這次做了兩件事：用 Go 寫一支後端 API，再讓打卡鐘的韌體連上它。韌體另外開成 v2.0.1，沒有啟用後端時，行為和原本的 v1.3.34 一樣。

## 整體架構

```
刷卡 → 打卡鐘（先存 Flash）→ http／https → IIS 或 nginx 的 /api → Go 後端 → SQL Server／MySQL
```

| 部分 | 使用的技術 |
| --- | --- |
| 後端 | Go 1.27，標準函式庫 `net/http`＋`database/sql` |
| 資料庫 | SQL Server 或 MySQL／MariaDB，用設定切換 |
| 部署 | IIS 的 `/api`、nginx 反向代理、Docker、Kubernetes |
| 驗證 | `X-API-Key` 標頭 |
| 打卡鐘 | ESP32-C3 SuperMini，韌體 v2.0.1（ESPHome 2026.11、ESP-IDF 5.5） |

後端沒有用 Web 框架。Go 1.22 之後，`http.ServeMux` 就能直接寫 HTTP 方法和路徑參數，這種規模的 API 已經夠用：

```go
v1.HandleFunc("GET "+basePath+"/v1/employees", a.listEmployees)
v1.HandleFunc("PUT "+basePath+"/v1/employees/{employee_no}/card", a.registerCard)
v1.HandleFunc("POST "+basePath+"/v1/attendance", a.createRecord)
v1.HandleFunc("PATCH "+basePath+"/v1/attendance/{record_id}", a.updateRecord)
```

第三方套件只直接用了 MySQL 和 SQL Server 的驅動程式，編譯出來就是一個執行檔，放到 Windows 主機上不必安裝 Go。

## 一份 SQL，兩種資料庫

麻煩的是兩邊的資料表命名不同：MySQL 是 `employee_no`，SQL Server 是 `EmployeeNo`。參數寫法、分頁和鎖定語法也都不一樣。

我不想同一個查詢寫兩份，又覺得為了幾個查詢搬 ORM 進來太重，所以只做了一層很薄的轉換。查詢裡的名稱一律寫成 `{snake_case}`，參數一律寫 `?`：

```go
`SELECT {employee_no}, {employee_name} FROM {employees} WHERE {employee_no} = ?`
```

送出前再依資料庫轉換：

| | MySQL／MariaDB | SQL Server |
| --- | --- | --- |
| 名稱 | `` `employee_no` `` | `[EmployeeNo]` |
| 參數 | `?` | `@p1` |
| 分頁 | `LIMIT ? OFFSET ?` | `OFFSET ? ROWS FETCH NEXT ? ROWS ONLY` |
| 鎖定 | `FOR UPDATE` | `WITH (UPDLOCK, HOLDLOCK)` |

要連哪個資料庫，由連線字串的**名稱**決定，命名方式和 .NET 的 `ConnectionStrings` 相同，可以直接沿用原系統的連線字串：

```ini
DB_CONNECTION_NAME=HrSqlSrv

ConnectionStrings__HrSqlSrv=Server=127.0.0.1,1433;Database=HR;User Id=帳號;Password=密碼;Encrypt=True;TrustServerCertificate=True
ConnectionStrings__HrSqlSrv_ProviderName=sqlsrv
```

名稱打錯時，程式會直接拒絕啟動，不會偷偷改連別的資料庫。另外有一支 `GET /api/v1/connection`，回傳的資料庫名稱和版本是當下向資料庫查出來的，不是把設定檔唸一遍，用來確認「現在到底連到哪裡」。

## 8 小時內不重複打卡

打卡分成上班、下班、加班上班、加班下班四種狀態。同一個人在 8 小時內重複打同一種卡時，不再新增紀錄，而是回報先前那一筆：

```json
{
  "code": "already_punched",
  "error": "王小明已於 2026-03-01 08:30:00 打過上班卡，8 小時內不重複記錄",
  "record": {"record_id": 123, "status": "in", "status_name": "上班"}
}
```

HTTP 狀態碼是 409。停用員工、卡片衝突也會回 409，所以多放一個 `code`，讓打卡鐘分得出「已經打過」和「被拒絕」。

規則很簡單，要小心的是並行：兩個請求同時進來，都查到「沒有紀錄」，就會各寫一筆。解法是在交易裡先鎖住那位員工，再檢查、再寫入，讓同一個人的打卡排隊處理。

這裡還有一個 MySQL 的細節。預設的隔離等級下，交易的快照從**第一次一般讀取**開始算。如果在交易裡先查卡號、再鎖員工，等到輪到自己時，看到的還是舊快照，剛寫進去的那筆根本看不到。所以用卡號找人這一步，要刻意放在交易外面。

## 放進 IIS 的 /api

員工管理系統本來就跑在 IIS 上，後端就做成底下的一個應用程式 `/api`。IIS 用的是 ASP.NET Core Module，它其實不在意後面是不是 .NET，只要能啟動執行檔、把埠號交給它就行：

```xml
<aspNetCore processPath=".\nfc-attendance-server.exe" hostingModel="OutOfProcess" />
```

IIS 會用環境變數 `ASPNETCORE_PORT` 告訴程式該聽哪個埠，Go 這邊讀出來使用就好。

有兩個地方要先注意：

- WebDAV 模組會攔截 `PUT` 和 `DELETE`，要在 `web.config` 裡移除 `WebDAVModule`
- `/api` 應用程式會接管整個網站 `/api` 開頭的網址；原系統如果已經有自己的 `/api`，要換一個別名

如果是單獨執行，專案裡也有 Dockerfile。最後的映像用 distroless，沒有 shell，也不以 root 執行，大小約 20 MB。

## 打卡鐘：先存本機，再上傳

後端好了，接著是韌體。第一個決定是**打卡永遠先寫進打卡鐘的 Flash，再上傳**。網路斷了、伺服器在更新，都不應該讓人站在門口打不了卡。

原專案的每筆打卡紀錄本來就有遞增的寫入序號，所以我沒有另外做一份待傳佇列，只多記一個數字：「已經傳到第幾筆」。比它大的就是還沒傳的，斷電重開後從這裡接著傳。

HTTP 請求放在獨立的 FreeRTOS task 裡執行，伺服器再慢，主迴圈也不會停下來，照樣能刷下一張卡。刷卡後最多等 3 秒，等不到回應就先當作成功，之後再補傳：

| 情況 | 蜂鳴器 |
| --- | --- |
| 後端已記錄 | 1 聲 |
| 連不上後端，已存在本機 | 1 聲 |
| 8 小時內已打過相同類型 | 2 聲 |
| 卡片未登記、員工停用或後端拒絕 | 3 聲 |

補傳最怕的是「伺服器其實已經收到，但回應在路上掉了」。打卡鐘不知道有沒有成功，只能再送一次。這時前面的 8 小時規則剛好派上用場：第二次會得到 `already_punched`，打卡鐘就知道這筆已經在資料庫裡，不會多出一筆。

### 不是每個 200 都算成功

判斷上傳有沒有成功時，不能只看狀態碼。路徑設錯時，請求可能會落到主網站，而主網站不管什麼網址都可能回一頁 HTML 和 200。如果打卡鐘把它當成功，那筆紀錄就消失了。

所以只有狀態碼正確，**而且**內容是這支 API 該有的 JSON，才算數。其他情況一律當成連不上：紀錄留著，稍後再試，並在網頁上顯示原因。

## 開機先取得所有員工

原本打卡鐘的員工要一位一位在網頁上建立。有了後端，就改成開機連上之後，先把員工名單抓回來：

```
GET /api/v1/employees?limit=10&offset=0
```

```json
{
  "items": [
    {"employee_no": "A001", "employee_name": "王小明", "card_number": "74-10-37-94", "is_active": true}
  ],
  "total": 1
}
```

API 刻意只給四個欄位。員工資料表裡還有身分證字號、電話和密碼雜湊，這些沒有理由送到一台掛在門口的裝置上。

ESP32-C3 的記憶體有限，所以一次只抓 10 位，全部收齊後才一次寫進 Flash，中途斷線不會留下半份名單。內容和本機一樣時就不寫，減少 Flash 磨損。

同步規則以後端為準，但有一個例外：**後端沒有卡號時，保留打卡鐘上已綁定的卡**。否則原本已經在用的打卡鐘，第一次連上後端，所有人的卡號就會被一片空白蓋掉。

還有卡號格式的問題。讀卡機給的是 `74-10-37-94`，資料庫裡可能是 `74103794` 或 `74:10:37:94`。後端比對時會忽略分隔符號，打卡鐘下載時也會轉成讀卡機的格式。

## http 和 https 都要能連

後端可能直接用 http，也可能在 nginx 後面走 https，所以設定頁讓使用者自己選通訊協定、主機名稱、連接埠和路徑。把整個網址貼進主機欄位，也會自動拆開。

公開 CA 的憑證沒有問題，麻煩的是內網常見的自簽憑證。最省事的做法是關掉憑證驗證，但這樣任何人都能假冒伺服器，把 API 金鑰騙走。

原本想讓使用者貼上整張憑證，但打卡鐘的網頁伺服器一次只收 1 KB 的表單，存設定的空間也不大。最後改成只記憑證的 **SHA-256 指紋**，64 個字元就夠了：

1. 第一次連線時，打卡鐘拒絕連線，並在網頁上顯示伺服器憑證的指紋
2. 管理員到 nginx 主機上核對
3. 一致才按「信任」，之後就只認這一張憑證

```bash
openssl x509 -in /路徑/憑證.crt -noout -fingerprint -sha256
```

在按下信任之前，連線停在 TLS 交握，API 金鑰和打卡資料都不會送出去。

nginx 這邊要注意，如果把 `http` 全部轉址到 `https`，打卡鐘選 `http` 會連不上，因為我刻意讓它不跟隨轉址，以免金鑰被帶到別的主機。另外要保留 TLS 1.2，不能只開 1.3。

## 換了 ESPHome 版本就編譯失敗

韌體在 ESPHome 2026.8.1 編譯正常，換到 2026.11.2 就出現：

```
fatal error: esp_tls_errors.h: No such file or directory
```

原因是新版為了縮小韌體，預設排除了更多 ESP-IDF 元件，`esp-tls` 就是其中之一。

這時如果只想辦法補上標頭檔的路徑，並不是好解法。新版還會在沒有元件提出需求時，把整個 TLS 功能從 mbedTLS 拿掉。正確的方式是在元件的 `__init__.py` 裡明確提出需求，舊版沒有這個函式，就沿用原本的寫法：

```python
if hasattr(esp32, "request_http_client"):
    esp32.request_http_client()
else:
    esp32.include_builtin_idf_component("esp_http_client")
    esp32.include_builtin_idf_component("esp-tls")
```

加上後端連線之後，程式區用到約 95%，再加功能就得先想辦法瘦身了。

## 設定都對，還是連不上

燒進打卡鐘後，日誌出現的是：

```
Cannot connect: ESP_ERR_HTTP_CONNECT (ESP_ERR_ESP_TLS_CONNECTION_TIMEOUT)
連線失敗：主機沒有回應; next attempt in 60 s
```

這次有分清楚錯誤訊息的好處就出來了。金鑰錯會顯示「API 金鑰不正確」，路徑錯會顯示「找不到打卡 API」；而這裡是逾時，代表連線根本沒建立，不用去翻金鑰和路徑。

從有線網路的電腦開後端的 `/api/healthz`，回應正常。再看 IP 才發現，打卡鐘連的 Wi-Fi 和後端在**不同網段**，最可能就是中間的路由器或防火牆沒有放行。

確認方式和上一篇的 AP 隔離一樣：手機連上同一個 Wi-Fi，**關掉行動網路**，再開後端的 `/api/healthz`。打不開，就是網路的問題，可以這樣處理：

- 讓打卡鐘改連和後端同網段的 Wi-Fi
- 或在路由器放行打卡鐘網段到後端的 80／443 埠，並確認有回程路由
- 後端主機的防火牆如果只允許本機子網路，也要把打卡鐘的網段加進去

## 怎麼測試

斷線、回應遺失、憑證被換掉這些情況，用實機很難重現。所以我把打卡鐘的 C++ 原始碼拿到 Linux 上編譯，只把 Flash、Wi-Fi 這些硬體換成模擬的，再連到真正在執行的 Go 後端，可以隨時「拔網路線」或「斷電」。目前 74 項檢查都通過。

後端的測試則會在 SQL Server 上建立暫時的資料庫，跑完就刪掉，包含同一個人同時送出 8 次打卡、只能留下一筆的情況。

不過模擬終究不是實機。從實體打卡鐘刷卡、一路寫進 SQL Server 的完整流程，https 在 ESP32-C3 上的連線速度和記憶體用量，以及 MySQL 的並行鎖定，都還沒有在真實環境驗證，正式使用前要再測過。

## 小結

這次讓我記住三件事：

- 裝置端要假設網路隨時會斷：先存本機、再上傳，並讓重送不會產生重複資料，後面的問題就少了一大半
- 錯誤訊息值得多花時間：逾時、金鑰錯、路徑錯、憑證不受信任分開顯示，現場看一眼就知道該找誰
- 不要為了方便就關掉憑證驗證：比對指紋只多一個步驟，就能在自簽憑證下維持安全

後端、韌體和部署範例都放在 [GitHub 專案](https://github.com/libra819/ESP32C3_SuperMin_RC522_NFC-attendance-clock)裡。打卡鐘的核心仍然是原作者 shihkefa 的成果，再次感謝。
