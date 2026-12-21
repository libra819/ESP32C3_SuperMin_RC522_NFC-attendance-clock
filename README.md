# 四按鍵 NFC 打卡鐘｜ESP32-C3 SuperMini 版＋後端連線

本專案以 [shihkefa](https://github.com/shihkefa) 的 [四按鍵 NFC 打卡鐘](https://github.com/shihkefa/ESP32C3_RC522_NFC-attendance-clock) 為基礎，改用 **ESP32-C3 SuperMini＋插座式擴充板**。另外加入多台部署、圓形 WS2812B 狀態燈、防水盒開孔圖，以及把打卡上傳到資料庫的後端伺服器。

> 原作者的完整專案說明（YD-ESP32-C3 版的接線、功能介紹、管理網頁截圖）保留在 [README_ORIGINAL.md](./README_ORIGINAL.md)。

## 感謝原作者

打卡鐘的核心都是原作者 **shihkefa** 的成果，包括：

- RC522 讀卡與四種打卡模式
- 員工與卡片管理、管理員補打卡、每日備註
- Excel 工時彙總、JSON 備份還原
- 管理網頁與 `attendance_web` 元件

原作者把這些完整開源，還寫了清楚的燒錄教學，我才能在這個基礎上改到 SuperMini，並接上公司的系統。在此誠摯感謝 shihkefa 的分享。

如果你使用的是原版 YD-ESP32-C3 開發板，請直接參考[原作者的專案](https://github.com/shihkefa/ESP32C3_RC522_NFC-attendance-clock)。

## 和原專案的差異

| 項目 | 原專案（v1.3.34） | 本專案 |
| --- | --- | --- |
| 主控板 | YD-ESP32-C3（CH340、板載 WS2812） | ESP32-C3 SuperMini＋擴充板，杜邦線直接插 |
| DS3231 | GPIO18／19 | GPIO8／9（SuperMini 的 GPIO18／19 是 USB） |
| 狀態燈 | 板載 WS2812（GPIO8） | 外接圓形 WS2812B（直徑 12.5 mm，GPIO20） |
| 模式提示 | 燈號 | 燈號＋蜂鳴器長音 1～4 聲 |
| 蜂鳴器 | 高電平觸發 | 預設低電平觸發的有源模組（`inverted: true`） |
| 預設排程 | 無 | 08:00 上班、15:00 下班、18:00 加班上班、02:00 加班下班 |
| 多台部署 | 一份 YAML | 每台一個小檔，引用共用主檔；熱點與網址跟著裝置名稱變 |
| 後端 | 無 | v2.0.1 可上傳打卡到 Go 後端（MySQL／MariaDB／SQL Server） |
| 外殼 | 無 | 防水盒開孔圖與盒內配置圖 |

⚠️ **不要把根目錄的 `nfc-attendance-clock-firmware.factory_1334.bin` 燒進 SuperMini。** 那是原版板子用的：它會把 GPIO18／19 當成 I²C，SuperMini 開機後 USB 會直接斷線，看起來就像板子壞了。SuperMini 請用本專案的 YAML 自行編譯。

## 選擇韌體版本

| 版本 | 適用情況 | 位置 |
| --- | --- | --- |
| **v1.3.34 SuperMini 版** | 單機使用，資料存在打卡鐘本身 | [firmware/v1.3.34](./firmware/v1.3.34/) |
| **v2.0.1 後端連線版** | 打卡要上傳到伺服器與資料庫；沒啟用後端時，行為和 v1.3.34 相同 | [firmware/v2.0.1](./firmware/v2.0.1/README.md) |

兩個版本都有這些 YAML：

| 檔案 | 用途 |
| --- | --- |
| `nfc-attendance-clock-supermini.yaml` | 主檔，讀取 `secrets.yaml` |
| `nfc-attendance-clock-supermini-public.yaml` | 不需要 `secrets.yaml`，使用預設密碼 |
| `nfc-attendance-clock-supermini_1.yaml`～`_4.yaml` | 1～4 號機，網址是 `nfc-attendance-clock-N.local`，只保留上班、下班排程 |

## 接線（SuperMini＋擴充板）

| 元件 | 接腳 | SuperMini |
| --- | --- | --- |
| RC522 | SCK／MISO／MOSI／SDA(SS) | GPIO4／5／6／7 |
| RC522 | RST、3.3V | 3V3 |
| DS3231 | SDA／SCL | GPIO8／9，VCC 只能接 3.3V |
| 有源蜂鳴器 | SIG | GPIO3 |
| 按鈕 | 上班／下班／加班上班／加班下班 | GPIO0／1／2／10，另一腳接 GND |
| 圓形 WS2812B | DI／VCC／GND | GPIO20／5V／GND，DO 不接 |

接之前請先用電錶量擴充板紅色 V 排針的電壓：不同賣家可能是 3.3V 或 5V。完整接線、啟動取樣腳的注意事項與 API 說明，請看下面的文件。

## 快速開始

在 Windows 上，請先把 ESP-IDF 放到短路徑，避免路徑過長造成編譯失敗（只需設定一次，之後重開 PowerShell）：

```powershell
[Environment]::SetEnvironmentVariable('ESPHOME_ESP_IDF_PREFIX', 'C:\eidf', 'User')
```

將 `secrets.example.yaml` 複製成 `secrets.yaml`，填好 Wi-Fi 與管理員密碼，接上 USB 後編譯並燒錄：

```powershell
cd firmware\v1.3.34
```

```powershell
esphome run nfc-attendance-clock-supermini_1.yaml
```

第一次選 USB 的 COM 埠；之後可選 OTA 無線更新。燒好後開啟 `http://nfc-attendance-clock-1.local/attendance/`，帳號 `admin`，密碼是 `secrets.yaml` 裡的 `attendance_web_password`。

## 文件

| 文件 | 內容 |
| --- | --- |
| [SuperMini 版說明](./docs/SUPERMINI.md) | 和原版的差異、蜂鳴器與燈號、Windows 編譯問題、多台部署 |
| [腳位與 API 連線方式](./docs/SUPERMINI_PINOUT_API.md) | 擴充板接線、Home Assistant 原生 API、打卡 HTTP API、預設排程 |
| [ESPHome 燒錄教學](./docs/ESPHOME_FLASHING.md) | 原作者撰寫：檔案放哪裡、首次 USB、後續 OTA |
| [v2.0.1 後端連線版](./firmware/v2.0.1/README.md) | 設定後端連線、https 憑證指紋 |
| [後端伺服器](./backend/server/README.md) | Go HTTP API，支援 MySQL／MariaDB 與 SQL Server，可用 IIS、nginx、Docker、Kubernetes 部署 |
| [資料表結構](./backend/SQL/) | MySQL 與 SQL Server 的建表與升級腳本 |
| [防水盒開孔圖](./docs/enclosure/) | R13-507 16 mm 按鈕、USB-C 長圓孔；含 F 型 115 × 90 × 55 版本 |
| [改裝紀錄](./docs/blog/esp32c3-supermini-attendance-clock.md) | 從 YD-ESP32-C3 改到 SuperMini 的過程與踩到的問題 |
| [原作者 README](./README_ORIGINAL.md) | 原版功能介紹、硬體圖片、管理網頁截圖 |

## 授權

原專案目前沒有附上授權條款。若要轉載或商業使用原作者的程式與文件，請先聯繫[原作者 shihkefa](https://github.com/shihkefa)。
