# SuperMini 打卡鐘：目前腳位接法與 API 連線方式

適用：`firmware/v1.3.34/nfc-attendance-clock-supermini.yaml`（及 `-public.yaml`）
硬體：ESP32-C3 SuperMini＋插座式擴充板、RC522、DS3231、有源蜂鳴器、四顆按鍵、圓形 WS2812B 狀態燈（直徑 12.5 mm，接 GPIO20）。切換模式時燈色改變，蜂鳴器也會響長音確認。

完整背景說明與燒錄步驟見 [SuperMini 版說明](./SUPERMINI.md)。

---

## 一、腳位總表

| GPIO | 接什麼 | 擴充板上要用的針 |
| --- | --- | --- |
| GPIO0 | 上班按鍵（綠） | S（黃）＋ G（黑） |
| GPIO1 | 下班按鍵（紅） | S（黃）＋ G（黑） |
| GPIO2 | 加班上班按鍵（黃） | S（黃）＋ G（黑） |
| GPIO3 | 有源蜂鳴器 SIG | S（黃）＋ V（紅）＋ G（黑） |
| GPIO4 | RC522 SCK | S（黃） |
| GPIO5 | RC522 MISO | S（黃） |
| GPIO6 | RC522 MOSI | S（黃） |
| GPIO7 | RC522 SDA（SS） | S（黃） |
| GPIO8 | DS3231 SDA | S（黃）；這組的 V、G 給 DS3231 供電 |
| GPIO9 | DS3231 SCL | S（黃） |
| GPIO10 | 加班下班按鍵（藍） | S（黃）＋ G（黑） |
| GPIO20 | 圓形 WS2812B 的 DI | S（黃）；VCC 接 5V、GND 接 G |
| GPIO21 | 未使用（開機會送出訊息，不建議接燈） | — |
| 3V3 | RC522 的 3.3V 與 RST | 藍色 `3V3` 針 |

擴充板每個 GPIO 有三根針：**黃色 S＝訊號、紅色 V＝電源、黑色 G＝接地**。排針實際順序以手上擴充板的絲印為準。

> ⚠️ **先用電錶量紅色 V 排針對 GND 的電壓。** 量到 3.3V 才能把模組 VCC 接在紅色 V 針；量到 5V 的話，RC522、DS3231、蜂鳴器的 VCC 一律改接藍色 `3V3` 針，否則 DS3231 與 RC522 可能燒毀。

## 二、各模組接法

### 四顆模式按鍵

按鍵兩隻腳不分正負，一隻接該 GPIO 的 **S（黃）**，另一隻接同一組的 **G（黑）**。不需外加電阻，韌體已開啟內部上拉。

| 按鍵 | GPIO | 切換後提示音 |
| --- | --- | --- |
| 上班（綠） | GPIO0 | 長音 1 聲 |
| 下班（紅） | GPIO1 | 長音 2 聲 |
| 加班上班（黃） | GPIO2 | 長音 3 聲 |
| 加班下班（藍） | GPIO10 | 長音 4 聲 |

### 有源蜂鳴器（3.3V、低電平觸發模組）

| 蜂鳴器 | 擴充板 |
| --- | --- |
| I/O（SIG） | GPIO3 的 S（黃） |
| VCC | GPIO3 的 V（紅），須為 3.3V |
| GND | GPIO3 的 G（黑） |

必須是**有源**蜂鳴器。無源蜂鳴器需要 PWM 訊號才能發聲，接在這裡只會有很小的聲音或完全不響。

SuperMini 版 YAML 預設搭配**低電平觸發**模組：GPIO3 為低電位時才響，因此 YAML 已把 GPIO3 設為 `inverted: true`。

| 症狀 | 原因與處理 |
| --- | --- |
| 待機時一直「嗶——」，刷卡成功時反而停一下 | 模組是低電平觸發，但 YAML 沒有反向。確認 `output` 的 GPIO3 有 `inverted: true` |
| 待機安靜，但刷卡、切換模式都不響 | 模組是**高電平觸發**，把 `inverted: true` 改成 `inverted: false` 後重新燒錄 |
| 通電或按 RESET 的瞬間短響一下 | 正常。韌體開始執行前 GPIO3 還沒設定，低電平觸發模組可能短暫發聲 |

```yaml
output:
  - platform: gpio
    pin:
      number: GPIO3
      inverted: true   # 低電平觸發；高電平觸發模組改成 false
    id: buzzer_output
```

### RC522 讀卡器

| RC522 | 擴充板 |
| --- | --- |
| SDA（SS） | GPIO7 的 S（黃） |
| SCK | GPIO4 的 S（黃） |
| MOSI | GPIO6 的 S（黃） |
| MISO | GPIO5 的 S（黃） |
| IRQ | 不接 |
| GND | 任一黑色 G 針 |
| RST | 3.3V |
| 3.3V | 3.3V |

RST 與 3.3V 都接 3.3V：一條接藍色 `3V3` 針，另一條接一根量過是 3.3V 的紅色 V 針。

### DS3231 備用時鐘

| DS3231 | 擴充板 |
| --- | --- |
| SDA | GPIO8 的 S（黃） |
| SCL | GPIO9 的 S（黃） |
| VCC | GPIO8 的 V（紅），**必須是 3.3V** |
| GND | GPIO8 的 G（黑） |
| SQW、32K | 不接 |

開機後 ESPHome 日誌的 I²C 掃描應看到 `0x68`（DS3231）與 `0x57`（AT24C32）。

### 圓形 WS2812B 狀態燈（直徑 12.5 mm）

| WS2812B | 擴充板 |
| --- | --- |
| DI | GPIO20 的 S（黃） |
| VCC | **5V** 針（擴充板或 SuperMini 的 `5V`） |
| GND | GPIO20 的 G（黑） |
| DO | 不接（只有串接第二顆燈時才用） |

* 板子兩側各有一組三角形符號，**箭頭指向燈的那一側是 DI**。接到 DO 燈不會亮。
* VCC 接 5V 亮度較高、顏色也準。GPIO20 的 3.3V 訊號大多數 WS2812B 都能接受；若出現亂閃或顏色錯，把 VCC 改接 `3V3` 再試。
* 線材建議直接焊在燈板的四個焊盤上，再接杜邦線到擴充板。

| 燈號 | 意思 |
| --- | --- |
| 綠／紅／暖黃／藍 恆亮 | 上班／下班／加班上班／加班下班 |
| 七彩循環 | 等待登記新卡 |
| 橘燈每 0.5 秒閃一次 | Wi-Fi 尚未連線或已斷線 |

```yaml
light:
  - platform: esp32_rmt_led_strip
    id: status_rgb
    pin: GPIO20
    num_leds: 1
    rgb_order: GRB
    chipset: WS2812
```

## 三、開機注意事項

GPIO2、GPIO8、GPIO9 是 ESP32-C3 的**啟動取樣腳**，開機瞬間必須是高電位，否則板子會停在燒錄模式：此時沒有日誌、按鍵不會響、也不會連上 Wi-Fi。

* 通電或按 RESET 時，**不要按住加班上班鍵（GPIO2）**。
* SuperMini 上的 **BOOT 鍵接在 GPIO9**，平常不要按。
* DS3231 的 **VCC 一定要接好**。沒通電的 DS3231 會把 SDA／SCL（GPIO8／9）拉低，導致開不了機。
* SDA、SCL 要插在**黃色 S 針**，插到黑色 G 針等於把 GPIO8／9 接地。
* 開機讀取 DS3231 時，SuperMini 的藍色小燈閃一下屬正常（GPIO8 同時連著它）。

---

## 四、預設自動切換排程

SuperMini 版 YAML 內建以下出廠排程，四種模式都啟用：

| 時間 | 切換為 | 提示音 |
| --- | --- | --- |
| 08:00 | 上班 | 長音 1 聲 |
| 15:00 | 下班 | 長音 2 聲 |
| 18:00 | 加班上班 | 長音 3 聲 |
| 02:00（隔天凌晨） | 加班下班 | 長音 4 聲 |

* 支援跨午夜：18:00 進入加班上班模式後，會一直維持到隔天 02:00 才切換為加班下班，再到 08:00 切回上班。
* 手動按鍵或從網頁、Home Assistant 切換模式後，會維持到下一個排程時間。
* 需要有效時間（DS3231 或網路校時）才會依排程切換。

### 優先順序：網頁設定會覆蓋出廠排程

出廠排程只在裝置**沒有已儲存的排程**時使用。在「系統設定 → 自動模式切換」按下儲存後，設定會寫入 Flash 的 NVS 區，之後以網頁設定為準：

| 更新方式 | 已儲存的排程 |
| --- | --- |
| OTA 無線更新（`esphome run` 選 Over The Air） | **保留**，不會變回出廠排程 |
| USB 燒錄 Factory 韌體（`esphome run` 選 COM 埠、ESPHome Web） | **清除**，重開機後改用 YAML 的出廠排程 |

USB 燒錄 Factory 韌體會覆寫 NVS 區，所以網頁改過的管理員密碼也會一起回到 `secrets.yaml` 的初始值，透過網頁配網的 Wi-Fi 也要重新設定。員工、卡號、刷卡紀錄與備註存在另外的分割區，不受影響。

想恢復成出廠排程時，在網頁把時間改回上表並儲存即可；或用 USB 重新燒錄 Factory 韌體。

開機日誌會顯示目前採用哪一種：

* `Using the default schedule ... in 08:00, out 15:00, overtime in 18:00, overtime out 02:00`：使用出廠排程。
* `Loaded the four-mode automatic schedule from Flash`：使用網頁儲存過的排程。

### 修改出廠排程（YAML）

出廠排程寫在 YAML 的 `attendance_web:` 底下：

```yaml
attendance_web:
  # ...其他設定不變...
  default_schedule:
    clock_in: "08:00"
    clock_out: "15:00"
    overtime_in: "18:00"
    overtime_out: "02:00"
```

* 時間**一定要加引號**，格式為 `HH:MM`（24 小時制）。沒加引號時，YAML 會把 `08:00` 讀成數字，編譯時會出現錯誤提示。
* 列出的模式會啟用，刪掉某一行就代表出廠時不啟用該模式。
* 已啟用的模式不能設定相同時間，至少要列一個模式。
* 不寫 `default_schedule:` 時，使用原版預設：00:00 上班、14:00 下班，加班排程關閉。

---

## 五、連線方式總覽

| 方式 | 位址 | 帳號／驗證 | 用途 |
| --- | --- | --- | --- |
| 管理網頁 | `http://<裝置名稱>.local/attendance/`（預設 `nfc-attendance-clock`）或 `http://裝置IP/attendance/` | `admin`＋管理員密碼 | 日常管理、員工、報表 |
| 打卡 HTTP API | `http://裝置IP/attendance/api/...` | HTTP Basic：`admin`＋管理員密碼 | 程式或腳本存取資料 |
| ESPHome 原生 API | `裝置IP:6053` | 目前未設加密金鑰 | Home Assistant 整合 |
| OTA 更新 | `esphome run` 選 Over The Air | — | 無線更新韌體 |
| 備用熱點 | `<裝置名稱>-Fallback`（預設 `nfc-attendance-clock-Fallback`），密碼 `change-me-1234`，配網頁 `http://192.168.4.1/` | — | Wi-Fi 連不上時重新配網 |
| USB 日誌 | `esphome logs` 選 COM 埠 | — | 除錯、看開機訊息 |

* 管理員密碼初始值為 `secrets.yaml` 的 `attendance_web_password`（公開版為 `change-me-1334`）。在管理頁修改後，網頁登入、HTTP API 與敏感操作會一起改用新密碼。
* 電腦與打卡鐘必須能互相連通。若基地台開啟「AP 隔離／無線隔離」或使用訪客網路，接網路線的電腦會連不到打卡鐘，`.local` 名稱也找不到。請關閉隔離，或讓電腦連同一個 Wi-Fi。
* 部分網路不支援 mDNS（`.local`），請改用路由器配發給打卡鐘的 IP。建議在路由器設定 DHCP 保留，讓 IP 固定不變。

## 六、ESPHome 原生 API（Home Assistant）

YAML 已啟用 `api:`，連接埠 **6053**，`reboot_timeout: 0s`（沒有 Home Assistant 連線時也不會自動重啟）。

### 加入 Home Assistant

1. 同一區域網路內的 Home Assistant 通常會自動發現 `nfc-attendance-clock`，按「設定」即可。
2. 沒有自動發現時：「設定 → 裝置與服務 → 新增整合 → ESPHome」，主機填 `192.168.x.x`（打卡鐘 IP），連接埠 `6053`。
3. 目前 YAML **沒有設定加密金鑰**，所以不會要求輸入金鑰。

### 提供的實體

| 實體 | 類型 | 說明 |
| --- | --- | --- |
| `打卡模式 ATTENDANCE_MODE` | 下拉選單 | 顯示並切換上班／下班／加班上班／加班下班 |
| `立即同步時間 SYNC_NOW` | 按鈕 | 立即重新校時 |
| `最後刷卡資訊 LAST_CARD` | 文字 | 時間｜姓名｜卡號｜結果 |
| `最後刷卡員工 LAST_CARD_EMPLOYEE` | 文字 | 最後刷卡的員工 |
| `最後刷卡卡號 LAST_CARD_UID` | 文字 | 最後刷卡的卡號 |
| `最後刷卡結果 LAST_CARD_RESULT` | 文字 | 成功或失敗原因 |
| `最後校時時間 LAST_SYNC` | 文字（診斷） | 最近一次校時時間 |
| `目前校時來源 TIME_SOURCE` | 文字（診斷） | SNTP、DS3231 或手動 |
| `打卡鐘時間有效 TIME_VALID` | 二元感測器（診斷） | 時間無效時無法打卡 |
| `DS3231連線 RTC_CONNECTED` | 二元感測器（診斷） | 備用時鐘是否連線 |
| `打卡鐘網路 ONLINE` | 二元感測器（診斷） | 網路狀態 |
| `上班按鍵 IN` 等四顆按鍵 | 二元感測器 | 實體按鍵按下狀態 |
| `設備IP位址 IP_ADDRESS` | 文字 | 目前 IP |
| `WiFi訊號 WIFI_SIGNAL` | 感測器 | 訊號強度（dBm） |

自動化範例：以 `最後刷卡結果 LAST_CARD_RESULT` 變化作為觸發條件，異常時發送通知；或在排程中設定 `打卡模式 ATTENDANCE_MODE` 切換模式。從 Home Assistant 切換模式時，打卡鐘一樣會響對應的長音。

### 建議：加上 API 加密金鑰

未加密時，同網段任何裝置都能連上 6053 埠讀取實體與切換模式。若網路不完全可信，建議在 `secrets.yaml` 加入一組 32 位元組 Base64 金鑰（可從 [ESPHome 文件頁面](https://esphome.io/components/api/)產生），並在 YAML 改成：

```yaml
api:
  reboot_timeout: 0s
  encryption:
    key: !secret api_encryption_key
```

重新燒錄後，Home Assistant 會要求輸入同一組金鑰。

## 七、打卡 HTTP API

管理網頁本身就是透過這組 API 運作，也可以用 `curl`、腳本或其他系統呼叫。

### 驗證與基本規則

* 所有 `/attendance/...` 路徑都需要 **HTTP Basic 驗證**：帳號 `admin`，密碼為目前的管理員密碼。
* 新增、修改、刪除等敏感操作，除了 Basic 驗證之外，還要在參數中再帶一次 `password`。
* 寫入類請求使用 `POST`，內容格式為 `application/x-www-form-urlencoded`。
* 回應為 JSON（UTF-8）。成功時為 `{"ok":true}`，失敗時為 `{"error":"原因"}`，HTTP 狀態碼為 400／403／409／500。
* 由其他網站網頁發出的跨來源請求會被拒絕（403）。curl、腳本與 Home Assistant 的請求不受影響。
* Windows PowerShell 請輸入 `curl.exe`，避免叫到 PowerShell 內建的別名。

以下範例中的 `192.168.11.54` 與 `你的密碼` 請換成自己的值。

### 讀取類（GET）

| 路徑 | 說明 |
| --- | --- |
| `/attendance/api/status` | 裝置狀態：`current_time`、`time_valid`、`time_source`、`mode`、`network_connected`、`wifi_ssid`、`ip_address`、`hostname`（裝置名稱）、`hardware_rtc_connected`、`enrolling`、`result`、自動排程設定、容量與 `free_heap` |
| `/attendance/api/employees` | 員工列表：`slot`、`id`（工號）、`name`、`uid`（卡號）、`active` |
| `/attendance/api/logs` | 最近 100 筆刷卡紀錄（兩個日曆月內）：`time`、`slot`、`id`、`name`、`action`。v2.0.1 可加 `?limit=10`，只取時間最近的 1～100 筆 |
| `/attendance/api/notes` | 每日請假／備註；可加 `paged=1&offset=0&limit=50` 分頁 |
| `/attendance/export.csv` | 兩個月內全部刷卡紀錄 CSV（時間、員工編號、姓名、狀態、備註）。v2.0.1 採分批傳送（chunked），沒有 `Content-Length`；中途中斷時連線會直接關閉，用戶端會回報下載失敗 |
| `/attendance/export.xlsx` | Excel 匯出頁（在瀏覽器開啟後產生 XLSX） |

```powershell
curl.exe -u admin:你的密碼 http://192.168.11.54/attendance/api/status
```

```powershell
curl.exe -u admin:你的密碼 http://192.168.11.54/attendance/api/logs
```

```powershell
curl.exe -u admin:你的密碼 -o attendance.csv http://192.168.11.54/attendance/export.csv
```

### 切換打卡模式

`POST /attendance/api/mode`，參數 `mode`：

| `mode` | 模式 |
| --- | --- |
| `in` | 上班 |
| `out` | 下班 |
| `overtime_in` | 加班上班 |
| `overtime_out` | 加班下班 |

```powershell
curl.exe -u admin:你的密碼 -X POST -d "mode=in" http://192.168.11.54/attendance/api/mode
```

切換成功時，打卡鐘會響對應的長音。

### 修改自動切換排程

`POST /attendance/api/mode-schedule`，效果等同在網頁「系統設定 → 自動模式切換」按儲存，會寫入 Flash 並覆蓋出廠排程。所有參數都必須帶上：

| 參數 | 說明 |
| --- | --- |
| `password` | 管理員密碼 |
| `enabled` | `1`＝啟用自動切換，`0`＝全部關閉 |
| `clock_in_enabled`、`clock_out_enabled`、`overtime_in_enabled`、`overtime_out_enabled` | 各模式 `1` 啟用、`0` 停用 |
| `clock_in_time`、`clock_out_time`、`overtime_in_time`、`overtime_out_time` | `HH:MM` |

```powershell
curl.exe -u admin:你的密碼 -X POST --data-urlencode "password=你的密碼" -d "enabled=1&clock_in_enabled=1&clock_out_enabled=1&overtime_in_enabled=1&overtime_out_enabled=1&clock_in_time=08:00&clock_out_time=15:00&overtime_in_time=18:00&overtime_out_time=02:00" http://192.168.11.54/attendance/api/mode-schedule
```

v2.0.1 的狀態 API 另有兩項：

- `versions`：`epoch`、`settings`、`employees`、`notes`、`logs` 的版本號，數字與上次不同才需要重新讀取對應資料。重新開機後 `epoch` 會改變，此時所有資料都應重新讀取。
- `?brief=1`：只回傳會變動的欄位與 `versions`，省略裝置名稱、排程、容量與後端位址等設定。不加參數時回傳完整內容。

重新取得後端員工資料（v2.0.1）：`POST /attendance/api/backend-employees`，參數 `password`，回傳 `{"ok":true,"request":3}`。這只代表已開始，請再查詢狀態 API 的 `backend.employee_sync` 確認結果：

| 欄位 | 說明 |
| --- | --- |
| `state` | `idle` 尚未開始、`running` 進行中、`done` 完成、`failed` 失敗（會自動重試） |
| `request` | 最新一次請求的編號，`state` 屬於這一次。與 POST 回傳的編號相同且 `state` 為 `done`，即代表該次已完成；編號較大代表之後又有新的請求。重新開機後從頭編號 |
| `received`、`total` | 已取得筆數與後端總筆數 |
| `finished_at` | 最近一次成功的時間；時鐘尚未校時為空字串 |

`backend.employees` 是同一結果的中文說明，失敗原因也在這裡。

目前的排程可從 `GET /attendance/api/status` 的 `mode_schedule_enabled`、`*_schedule_enabled`、`*_time` 欄位查看。

### 員工管理

| 路徑 | 參數 | 說明 |
| --- | --- | --- |
| `POST /attendance/api/employee` | `password`、`code`（工號，最多 16 字）、`name`（最多 40 bytes）、`slot`（選填）、`active`（`0`＝停用） | 新增或更新員工。不帶 `slot` 時，工號已存在就更新，否則新增到空位 |
| `POST /attendance/api/delete` | `password`、`slot` | 刪除員工 |
| `POST /attendance/api/enroll` | `slot` | 進入登記卡片模式，接下來刷的卡會綁定給這位員工 |

```powershell
curl.exe -u admin:你的密碼 -X POST --data-urlencode "password=你的密碼" --data-urlencode "code=A001" --data-urlencode "name=王小明" http://192.168.11.54/attendance/api/employee
```

### 管理員補打卡

`POST /attendance/api/manual-punch`，參數：

| 參數 | 說明 |
| --- | --- |
| `password` | 管理員密碼 |
| `slot` | 員工槽位（從 `/api/employees` 取得） |
| `action` | `0`＝下班、`1`＝上班、`2`＝加班上班、`3`＝加班下班 |
| `timestamp` | Unix 時間（秒），須在最近兩個日曆月內，且不晚於裝置目前時間 |

### 其他端點

`/attendance/api/note`（新增／修改／刪除備註）、`manual-time`／`automatic-time`（手動校時與恢復自動校時）、`admin-password`（修改密碼）、`clear-logs`（清除全部刷卡紀錄）、`import-*`（JSON 備份還原流程）都需要管理員密碼，且會改動資料。建議透過管理網頁操作，不要直接呼叫。
