# ESP32-C3 SuperMini＋擴充板 版本（v1.3.34，外接圓形 WS2812B）

v1.3.34 的打卡、員工、Excel、備份等功能完全相同，只是把主控板從原本的 YD-ESP32-C3（CH340、板載 WS2812）換成 **ESP32-C3 SuperMini＋插座式擴充板**。擴充板每個 GPIO 都有「訊號／電源／GND」三排針，杜邦線可以直接插，不用焊接分線。

SuperMini 板上沒有 WS2812，這個版本改在 **GPIO20 外接一顆圓形 WS2812B（直徑 12.5 mm）** 當狀態燈，燈號和原版相同；切換模式時**蜂鳴器也會響長音確認**，看不到燈時也能分辨。

快速查表：[目前腳位接法與 API 連線方式](./SUPERMINI_PINOUT_API.md)（擴充板接線、Home Assistant 原生 API、打卡 HTTP API）。

> ⚠️ **不要把 `nfc-attendance-clock-firmware.factory_1334.bin` 燒進 SuperMini。** 那個 BIN 是給原本 YD-ESP32-C3 用的：它會把 GPIO18／19 當作 DS3231 的 I²C，但在 SuperMini 上這兩隻腳是 USB 本身，開機後 USB 會直接斷線，看起來像板子壞掉。SuperMini 請用本頁的 `nfc-attendance-clock-supermini.yaml` 自行編譯。

## 和原版的差異

| 差異 | 原 YD-ESP32-C3 | SuperMini 版 |
| --- | --- | --- |
| USB 燒錄 | CH340 走 UART0 | 晶片原生 USB（GPIO18／19），沒有 CH340 |
| 有引出的 GPIO | 含 GPIO18／19 | 只有 0～10、20、21 |
| DS3231 | GPIO18／19 | **GPIO8／9** |
| 狀態燈 | 板載 WS2812（GPIO8） | **外接圓形 WS2812B（GPIO20）** |
| 模式提示 | WS2812 顏色 | WS2812B 顏色＋**蜂鳴器長音** |

RC522、蜂鳴器與四顆按鍵的腳位都**沒有變**。

## 蜂鳴器提示

切換打卡模式時，蜂鳴器會響**長音**（每聲 0.3 秒），聲數對應按鍵順序：

| 模式 | 按鍵 | 提示音 |
| --- | --- | --- |
| 上班 | GPIO0（綠） | 長音 1 聲 |
| 下班 | GPIO1（紅） | 長音 2 聲 |
| 加班上班 | GPIO2（黃） | 長音 3 聲 |
| 加班下班 | GPIO10（藍） | 長音 4 聲 |

* 按下目前已經是的模式按鍵，也會再響一次，可用來「問」打卡鐘現在是什麼模式。
* 從管理網頁、Home Assistant 遠端切換，或每天自動排程切換時，也會響對應的提示音，讓現場的人知道模式變了。
* 開機時不會響模式提示音。

刷卡提示和原版相同，聲音長度不同，不會混淆：

* **短音 1 聲**：刷卡成功，或新卡登記完成。
* **短音 3 聲**（很快的嗶嗶嗶）：失敗，例如卡片未登記、已屬其他員工、時間尚未準備完成或保存失敗。

### 狀態燈（圓形 WS2812B）

燈號和原版相同，亮度 65%：

| 燈號 | 意思 |
| --- | --- |
| 綠燈恆亮 | 上班模式 |
| 紅燈恆亮 | 下班模式 |
| 暖黃燈恆亮 | 加班上班模式 |
| 藍燈恆亮 | 加班下班模式 |
| 紅橙黃綠青藍紫循環 | 等待登記新卡，登記完成後回到目前模式顏色 |
| 橘燈每 0.5 秒閃一次 | Wi-Fi 尚未連線或已斷線；只要 DS3231 時間正常，仍可照常刷卡 |

沒有接 WS2812B 時，韌體照樣可以運作，只是看不到燈號，模式請以蜂鳴器長音或管理網頁「總覽」為準。

## 預設自動切換排程

SuperMini 版出廠排程四種模式都啟用：**08:00 上班、15:00 下班、18:00 加班上班、02:00 加班下班**（跨午夜）。排程切換時一樣會響對應的長音。在網頁「系統設定 → 自動模式切換」儲存過之後，以網頁設定為準；USB 燒錄 Factory 韌體會清除已儲存的排程，恢復成出廠排程。修改出廠排程的方法與 API 見[腳位與 API 說明](./SUPERMINI_PINOUT_API.md#四預設自動切換排程)。

## 接線表

| 元件 | 元件腳位 | SuperMini 腳位 | 和原版比較 |
| --- | --- | --- | --- |
| RC522 | SCK | GPIO4 | 相同 |
| RC522 | MISO | GPIO5 | 相同 |
| RC522 | MOSI | GPIO6 | 相同 |
| RC522 | SDA（SS） | GPIO7 | 相同 |
| RC522 | RST | 3.3V | 相同（不接 GPIO） |
| RC522 | 3.3V／GND | 3V3／GND | 相同 |
| DS3231 | SDA | **GPIO8** | 原為 GPIO18 |
| DS3231 | SCL | **GPIO9** | 原為 GPIO19 |
| DS3231 | VCC／GND | 3V3／GND | 相同，只能用 3.3V |
| 有源蜂鳴器（低電平觸發） | SIG | GPIO3 | 腳位相同；YAML 已設 `inverted: true`，高電平觸發模組改成 `false` |
| 有源蜂鳴器 | VCC／GND | 3V3／GND | 相同 |
| 上班按鍵（綠） | 一端 | GPIO0，另一端 GND | 相同 |
| 下班按鍵（紅） | 一端 | GPIO1，另一端 GND | 相同 |
| 加班上班按鍵（黃） | 一端 | GPIO2，另一端 GND | 相同 |
| 加班下班按鍵（藍） | 一端 | GPIO10，另一端 GND | 相同 |
| 圓形 WS2812B | DI | **GPIO20** | 原為板載 GPIO8 |
| 圓形 WS2812B | VCC／GND | **5V**／GND | 新增；DO 不接 |

**GPIO21** 未使用，可留作日後擴充（開機時會送出訊息，不建議接燈）。

**WS2812B 注意**：一定要接 **DI**（箭頭指向燈的那一側），接到 DO 燈不會亮。VCC 接 5V 比較亮、顏色也準；GPIO20 送出的 3.3V 訊號大多數 WS2812B 都能接受，若出現亂閃或顏色錯，把 VCC 改接 3V3 再試。

### 腳位選擇的原因

* **GPIO8／9 給 DS3231**：這兩隻是 ESP32-C3 的啟動取樣腳，開機時必須是高電位。DS3231 模組上的 I²C 上拉電阻剛好讓它們保持高電位，是最安全的用法。GPIO8 同時連著板上的藍色 LED，開機讀取 DS3231 或校時寫入時藍燈可能閃一下，屬正常現象。GPIO9 也連著板上的 BOOT 按鍵，平常不要去按它。
* **GPIO2 的按鍵**：和原版相同，GPIO2 也是啟動取樣腳，**通電或重新啟動的瞬間不要按住加班上班按鍵**。

## 擴充板注意事項

1. **先量電源排針電壓。** 擴充板中間那排紅色（V）排針，不同賣家可能是 3.3V 或 5V，有些還有跳線可切換。接 DS3231、RC522、蜂鳴器之前，先用電錶量紅色排針對 GND 的電壓；**是 3.3V 才能直接接**。如果是 5V，這些模組的 VCC 改接擴充板上標示 `3V3` 的排針。
2. DS3231 一定要用 3.3V，避免 I²C 上拉到 5V 傷到 ESP32-C3；也不要讓藍色 DS3231 板上的充電電路對不可充電的 CR2032 充電。
3. 擴充板的白色 BAT 插座可以接鋰電池。若有接電池，停電時打卡鐘可繼續運作；請依擴充板賣家說明確認電池規格與充電方式。
4. SuperMini 插上擴充板時注意方向：USB-C 口朝外，腳位標號要和擴充板上的數字對齊。

## 編譯與燒錄

依 [ESPHome 燒錄教學](./ESPHOME_FLASHING.md) 操作，只有兩點不同：

1. **主設定檔改用 `nfc-attendance-clock-supermini.yaml`**（自行編譯，使用 `secrets.yaml`）。複製到 ESPHome 設定資料夾時，可以直接把它改名為 `nfc-attendance-clock.yaml`，或保留原名都可以；`attendance_partitions.csv` 與 `components/attendance_web/` 三個檔案照常複製。若不想建 `secrets.yaml`，可改用 `nfc-attendance-clock-supermini-public.yaml`，預設熱點為 `nfc-attendance-clock-Fallback`／`change-me-1234`，管理員 `admin`／`change-me-1334`，首次登入後請修改。
2. **USB 不需要 CH340 驅動。** SuperMini 用晶片原生 USB，用 Chrome／Edge 開 [ESPHome Web](https://web.esphome.io/) 按 `Connect` 時，選單中會出現 `USB JTAG/serial debug unit`。如果找不到裝置或燒錄失敗：
   * 按住板上的 **BOOT** 鍵，再按一下 **RESET**（或按住 BOOT 再插 USB），放開後重新 `Connect`。
   * 燒錄完成後按一下 **RESET** 讓它正常開機。
   * 換一條確定有資料線功能的 USB-C 線。

### Windows 編譯出現 `bits/os_defines.h: No such file or directory`

這不是程式錯誤，而是 Windows 路徑長度限制（260 字元）。ESPHome 預設把 ESP-IDF 工具鏈放在 `%LOCALAPPDATA%\esphome\Cache\idf`，路徑太深，GCC 找標頭檔時超過上限。把工具鏈改放到短路徑即可（第一次會重新下載工具鏈）：

```powershell
[Environment]::SetEnvironmentVariable('ESPHOME_ESP_IDF_PREFIX', 'C:\eidf', 'User')
```

設定後關掉再重開 PowerShell，重新執行 `esphome run …`。確認編譯成功後，可刪除舊的 `%LOCALAPPDATA%\esphome\Cache\idf` 釋放空間。另一種做法是以系統管理員身分開啟 Windows 長路徑支援（`LongPathsEnabled`）。

預設裝置名稱是 `nfc-attendance-clock`，所以管理網址是 `http://nfc-attendance-clock.local/attendance/`，Wi-Fi 連不上時開啟的備用熱點是 `nfc-attendance-clock-Fallback`。之後的韌體更新可照常使用 OTA（`Install → Wirelessly`）。只有一台打卡鐘時不需要改名；同一個網路要放多台時，請看下一節。

## 同一個網路有多台打卡鐘

每台打卡鐘都必須有**不同的裝置名稱**。名稱相同時，`.local` 網址會連到不固定的那一台，OTA 可能刷到錯的裝置，Home Assistant 也會把它們當成同一台。

裝置名稱決定了以下三件事，改名後會自動跟著變：

| 項目 | 預設（`nfc-attendance-clock`） | 例：第 2 台（`nfc-clock-2`） |
| --- | --- | --- |
| 管理網址 | `http://nfc-attendance-clock.local/attendance/` | `http://nfc-clock-2.local/attendance/` |
| 備用熱點（密碼都是 `change-me-1234`） | `nfc-attendance-clock-Fallback` | `nfc-clock-2-Fallback` |
| 管理頁「使用說明 → 管理網址」 | 顯示該台自己的網址 | 顯示該台自己的網址 |

另外，ESPHome 的編譯資料也會依名稱分開放在 `.esphome/build/<裝置名稱>/`，不同台之間不會互相覆蓋。

### 名稱規則

* 只用**小寫英文字母、數字和 `-`**，例如 `nfc-clock-2`、`clock-office`、`clock-gate-a`。
* **最多 23 個字元**。熱點名稱是「裝置名稱＋`-Fallback`」，Wi-Fi 熱點名稱上限 32 字元；名稱太長時，編譯會出現 `SSID can't be longer than 32 bytes` 錯誤。
* 已經在使用的打卡鐘盡量不要改名。如果要改，第一次更新時舊名稱還在使用，要用 IP 指定裝置（例如 `esphome run nfc-clock-2.yaml --device 192.168.11.54`），或改用 USB 燒錄；改名後 Home Assistant 也要重新加入。

### 做法：每台建一個小設定檔（建議）

在 `nfc-attendance-clock-supermini.yaml` 同一個資料夾，為每台建一個設定檔，例如 `nfc-clock-2.yaml`，內容只有幾行：

```yaml
substitutions:
  device_name: nfc-clock-2
  friendly_name: NFC 打卡鐘 2

packages:
  base: !include nfc-attendance-clock-supermini.yaml
```

* `device_name`：裝置名稱，依上面的名稱規則取名。
* `friendly_name`：Home Assistant 裡顯示的名稱，可以用中文。
* 其他所有設定都沿用 `nfc-attendance-clock-supermini.yaml`，同一份 `secrets.yaml`（Wi-Fi、管理員密碼）也會共用。之後修改主設定檔，每台重新燒錄就會套用。
* 檔案請用 UTF-8 編碼存檔（VS Code、記事本預設就是）。

燒錄與之後的 OTA 更新，都改成指定這台自己的設定檔：

```powershell
esphome run nfc-clock-2.yaml
```

第一次用 USB 燒錄時選 COM 埠；之後選 `Over The Air (nfc-clock-2.local)`，就會更新到正確的那一台。

### 另一種做法：指令中直接指定名稱

不想多建檔案時，也可以在指令裡覆蓋名稱：

```powershell
esphome -s device_name nfc-clock-2 run nfc-attendance-clock-supermini.yaml
```

這種做法**每次燒錄和 OTA 都要帶同樣的 `-s device_name`**，忘記帶就會變回預設名稱，容易刷錯台，所以比較建議用設定檔。`friendly_name` 也可以用 `-s friendly_name "..."` 指定；若 Windows 指令列中文顯示亂碼，改用設定檔的做法。

### 多台部署的建議

* 在路由器幫每台設定 **DHCP 保留 IP**，並在打卡鐘外殼貼上「名稱＋IP」標籤，`.local` 不能用時直接用 IP 連線。
* 每台的員工、卡片、刷卡紀錄、管理員密碼與排程都是**各自獨立**，不會互相同步：
  * 員工與卡片要在每一台分別登記。
  * 刷卡紀錄與 Excel 報表要每台分別下載。
  * 要把 A 台的員工複製到全新的 B 台，可把 A 台的 JSON 備份匯入 B 台。**匯入會先清空 B 台原有資料**，只適合用在還沒開始使用的新裝置。
* Home Assistant 會把每台顯示成不同的裝置，實體名稱前面會帶各自的 `friendly_name`。

## 從原本的 YD-ESP32-C3 搬到 SuperMini

1. 在舊打卡鐘管理頁「系統設定 → 資料備份與還原」下載完整 JSON 備份。
2. SuperMini 依上表接線，用 USB 燒錄 SuperMini 版 Factory 韌體。
3. 配網後登入管理頁，匯入剛才的 JSON 備份，員工、卡號、備註與刷卡紀錄就會回來。管理員密碼不在備份內，需要重新設定。

## 開機後確認

* 依序按四顆按鍵，應分別聽到長音 1、2、3、4 聲。
* ESPHome 日誌（USB 或無線）的 I²C 掃描應看到 `0x68`（DS3231）與 `0x57`（AT24C32）。
* 刷已登記的卡，蜂鳴器短音 1 聲；刷未登記的卡，短音 3 聲。

* 開機後未連上 Wi-Fi 時 WS2812B 會橘燈閃爍；連上後顯示目前模式顏色，按四顆按鍵應依序變成綠、紅、暖黃、藍。

管理頁「使用說明」的燈號說明同樣適用於 SuperMini 版。
