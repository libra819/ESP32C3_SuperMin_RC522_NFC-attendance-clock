---
title: 把 NFC 打卡鐘搬到 ESP32-C3 SuperMini：腳位重排、蜂鳴器與防水盒
slug: esp32c3-supermini-attendance-clock
date: 2026-12-21
author: libra Chen
category: 筆記
domains: [IoT, 硬體]
tags: [ESP32-C3, ESPHome, RC522, DS3231, WS2812B]
summary: 把 ESPHome 四按鍵 NFC 打卡鐘從 YD-ESP32-C3 改到 SuperMini＋擴充板，記錄腳位怎麼重排、踩到的燒錄與蜂鳴器問題，以及多台部署和裝進防水盒的做法。
---

公司想要一台簡單的打卡鐘，我找到 shihkefa 寫的[四按鍵 NFC 打卡鐘](https://github.com/shihkefa/ESP32C3_RC522_NFC-attendance-clock)：ESP32-C3 加 RC522 讀卡，用 ESPHome 編譯，管理網頁、員工、Excel 匯出都做好了。原版用的是 YD-ESP32-C3 開發板，我手上則是更小、更便宜的 ESP32-C3 SuperMini，再插在一塊每個 GPIO 都拉出「訊號／電源／接地」三根針的擴充板上，接線不必焊分線。

原本以為換塊板子、照抄接線就好，實際做下來，腳位、燒錄、蜂鳴器、網路、外殼都各卡了一下。這篇把過程整理起來。

## 整體架構

| 部分 | 使用的零件或技術 |
| --- | --- |
| 主控板 | ESP32-C3 SuperMini＋插座式擴充板 |
| 讀卡 | RC522（SPI） |
| 備用時鐘 | DS3231（I²C），斷網也能刷卡 |
| 提示 | 有源蜂鳴器、圓形 WS2812B（直徑 12.5 mm） |
| 輸入 | 四顆 R13-507 16 mm 按鈕：上班、下班、加班上班、加班下班 |
| 韌體 | ESPHome 2026.11、ESP-IDF 5.5 |
| 外殼 | F 型 ABS 防水盒 115 × 90 × 55 mm |

打卡邏輯、管理網頁和 API 都是原專案的 C++ 外部元件，這次幾乎沒動，改的大多是 YAML。

## SuperMini 和原版差在哪

最大的差別是 USB。YD-ESP32-C3 透過 CH340 晶片走 UART0 燒錄，所以原版把 GPIO18／19 拿去接 DS3231。SuperMini 沒有 CH340，直接用晶片內建的 USB，而這個 USB 佔用的正好就是 GPIO18／19。

也就是說，**原版的 Factory BIN 不能燒進 SuperMini**：開機後韌體把 USB 腳位改成 I²C，USB 會直接斷線，看起來就像板子壞了。

SuperMini 只引出 GPIO0～10、20、21，所以腳位要重新安排：

| 元件 | 原版 | SuperMini |
| --- | --- | --- |
| DS3231 SDA／SCL | GPIO18／19 | GPIO8／9 |
| 狀態燈 | 板載 WS2812（GPIO8） | 外接 WS2812B，GPIO20 |
| RC522、蜂鳴器、按鈕 | GPIO4～7、3、0／1／2／10 | 不變 |

日誌輸出也要改成走 USB：

```yaml
logger:
  hardware_uart: USB_SERIAL_JTAG
```

### 為什麼 DS3231 放 GPIO8／9

GPIO2、8、9 是 ESP32-C3 的啟動取樣腳（strapping pin），開機瞬間必須是高電位，否則會停在燒錄模式。DS3231 模組上本來就有 I²C 上拉電阻，接在這兩隻腳上剛好能把它們維持在高電位。

反過來說，如果 DS3231 沒通電或線插錯，GPIO9 被拉低，板子就開不了機。這件事後面真的遇到了。

## 先不接燈，用蜂鳴器確認模式

一開始我沒有買 WS2812，但原專案的打卡元件一定要綁一顆狀態燈。為了不改共用的 C++，我在 YAML 放了一顆不接任何腳位的「虛擬燈」：三個 `template` 輸出什麼都不做，組成一顆 `rgb` 燈交給元件。

模式提示改用蜂鳴器：上班、下班、加班上班、加班下班分別響長音 1～4 聲。為了讓按鈕、網頁、Home Assistant 和自動排程切換都會響，我沒有在每個入口各自加聲音，而是每 100 ms 檢查一次目前模式，有變就響：

```yaml
interval:
  - interval: 100ms
    then:
      - lambda: |-
          const std::string mode = id(attendance).attendance_mode_text();
          const bool changed = mode != id(last_mode_text);
          const bool announce = id(force_mode_beep) || (changed && id(mode_watch_ready));
          id(last_mode_text) = mode;
          id(mode_watch_ready) = true;
          id(force_mode_beep) = false;
          if (!announce)
            return;
          // 依模式決定響 1～4 聲
```

開機時讀到的模式只記錄、不響；按下目前已經是的模式按鈕，則用 `force_mode_beep` 強制再響一次，方便確認現在是什麼模式。長音每聲 0.3 秒，和刷卡的短音（成功 1 聲、失敗快速 3 聲）分得開。

## 在 Windows 編譯：找不到 `bits/os_defines.h`

第一次在 Windows 上 `esphome run`，編到一半出現：

```
fatal error: bits/os_defines.h: No such file or directory
```

檔案其實存在，問題出在 Windows 260 字元的路徑上限。ESPHome 預設把 ESP-IDF 放在 `%LOCALAPPDATA%\esphome\Cache\idf`，編譯器組出來的標頭檔路徑太長，就回報找不到。

解法是用環境變數把工具鏈放到短路徑：

```powershell
[Environment]::SetEnvironmentVariable('ESPHOME_ESP_IDF_PREFIX', 'C:\eidf', 'User')
```

重開 PowerShell 後就能編譯了。另外，ESP-IDF 不支援在 Git Bash（MSys）裡編譯，會出現 `MSys/Mingw is not supported`，請一律用 PowerShell 或命令提示字元。

## 燒完沒有日誌，按鈕也沒反應

第一次燒錄成功，但畫面一片空白，按按鈕也不響。這裡其實疊了兩個問題。

第一個是 COM 埠被佔用。SuperMini 燒完會重新啟動，USB 斷線再連上，但前一個 `esphome` 視窗還抓著舊連線，新的日誌收不到，另開視窗又出現 `Access is denied`。先把所有 `esphome` 視窗關掉、按一次 RESET，再執行 `esphome logs` 就好。

第二個才是真正開不了機：板子停在燒錄模式。拔掉 DS3231 的 SDA、SCL 後，按鈕馬上就有聲音了，原因就是前面說的 GPIO9。DS3231 的 VCC 沒接好時，模組會把 SCL 拉低，ESP32-C3 開機一看 GPIO9 是低電位，就進了燒錄模式。

擴充板還有一個陷阱：每組的紅色 V 針，不同賣家可能是 3.3V 也可能是 5V。DS3231 和 RC522 只能吃 3.3V，接之前一定要先用電錶量。

## 網頁打不開：AP 隔離

日誌顯示已經連上 Wi-Fi、拿到 IP，但不管用 `.local` 還是 IP，電腦都打不開管理網頁。

我從電腦這邊檢查：路由器連得到，ARP 表裡卻查不到打卡鐘的網卡位址，代表封包根本沒送到它那邊。再對照日誌，打卡鐘連上的基地台和路由器是不同的設備。

最可能的原因是那台基地台開了 AP 隔離（Client Isolation），連 Wi-Fi 的裝置和接網路線的電腦互相看不到。確認方式很簡單：用手機連同一個 Wi-Fi 開網頁，打得開就是被隔離了。這不是韌體問題，要到基地台關掉隔離，或讓管理用的電腦也連同一個 Wi-Fi。

## 有源蜂鳴器待機時一直「嗶——」

我一開始買的是無源蜂鳴器，聲音小到幾乎聽不到。原因是韌體只做開和關，無源蜂鳴器需要 PWM 訊號才會正常發聲。

換成有源蜂鳴器模組後，變成待機時一直響，刷卡成功反而停一下：這顆模組是**低電平觸發**，GPIO3 輸出低電位時才響。不用退貨，把輸出反向就好：

```yaml
output:
  - platform: gpio
    pin:
      number: GPIO3
      inverted: true   # 低電平觸發模組；高電平觸發改成 false
    id: buzzer_output
```

剩下一個小現象：通電或按 RESET 的瞬間會短響一下，因為韌體還沒開始執行前 GPIO3 尚未設定，這是正常的。

## 同一個網路放多台

要放四台時，如果全部燒同一份 YAML，四台的裝置名稱都是 `nfc-attendance-clock`，`.local` 網址、Home Assistant 裝置和備用熱點名稱都會撞在一起。

我的做法是保留一份主檔，每台只寫一個小檔案，用 ESPHome 的 `packages` 引用主檔，再覆寫名稱：

```yaml
substitutions:
  device_name: nfc-attendance-clock-1
  friendly_name: NFC 打卡鐘 1

packages:
  base: !include nfc-attendance-clock-supermini.yaml

# 這幾台不需要加班排程，從主檔的預設排程中移除
attendance_web:
  default_schedule:
    overtime_in: !remove
    overtime_out: !remove
```

主檔裡的備用熱點也改成跟著名稱變：

```yaml
wifi:
  ap: {ssid: "${device_name}-Fallback", password: "change-me-1234"}
```

Wi-Fi 熱點名稱上限是 32 個字元，扣掉 `-Fallback`，裝置名稱最多只能有 23 個字元。

改名後第一次用 OTA 更新會失敗，出現 `Error resolving IP address of ['nfc-attendance-clock-1.local']`。這很合理：板子上跑的還是舊韌體，名字還沒改過來。第一次要指定舊的位址：

```powershell
esphome run .\nfc-attendance-clock-supermini_1.yaml --device nfc-attendance-clock.local
```

之後就能直接用新名稱更新了。

另外要注意，網頁上存過的排程會存在 NVS，OTA 更新後仍以網頁設定為準；USB 燒錄則會清掉 NVS，排程、改過的管理員密碼和熱點設定的 Wi-Fi 都會恢復預設。所以 USB 重燒前，記得先在管理頁下載 JSON 備份。

## 加回圓形 WS2812B

用了一陣子，還是覺得看燈比聽聲音直覺，於是買了一顆直徑 12.5 mm 的圓形 WS2812B 小板。因為當初留了虛擬燈，換回真的燈只要改一段 YAML，C++ 完全不用動：

```yaml
light:
  - platform: esp32_rmt_led_strip
    id: status_rgb
    pin: GPIO20
    num_leds: 1
    rgb_order: GRB
    chipset: WS2812
```

接線是 DI 接 GPIO20、VCC 接 5V、GND 接地，DO 不接。選 GPIO20 而不是 GPIO21，是因為 GPIO21 在開機時會送出開機訊息，接燈的話開機會亂閃。燈板上的箭頭指向的那一側才是 DI，接到 DO 的話燈不會亮。

燈號沿用原版：綠燈上班、紅燈下班、暖黃燈加班上班、藍燈加班下班、七彩循環代表等待登記新卡、橘燈閃爍代表 Wi-Fi 沒連上。蜂鳴器的長音我保留了，燈和聲音同時提示。

## 裝進防水盒

最後要把四顆 R13-507 按鈕和所有模組裝進塑膠防水盒。按鈕的安裝孔是 16 mm，我請店家開 Ø16.2 的孔，留一點公差；電源線的孔要讓 USB-C 插頭整個穿過，依規格最大約 12.35 × 6.5 mm，所以開 16 × 8 mm、兩端 R4 的長圓孔。

我原本挑的是 115 × 90 × 55 mm，先依常見的盒子畫了一版，後來拿到店家的 F 型盒尺寸圖才發現，四角的螺絲柱比想像中大很多，第一版的 RC522 和下排按鈕都會撞到螺絲柱，只好依實際淨距重新排：

- RC522 貼在上蓋內側上半部，按鈕放在下半部，左右距中心線各 16 mm
- SuperMini 放在上方兩根螺絲柱中間，Type-C 朝下，線從兩排按鈕中間拉到側面的長圓孔
- WS2812B 貼在上蓋內側、四顆按鈕正中間；透明上蓋看得到燈，所以不用開孔，也不影響防水

![F 型防水盒上蓋開孔圖](../enclosure/115x90x55_F型/开孔图_F型115x90x55_1上盖.png)

這個尺寸真的很緊：RC522 離螺絲柱只有約 0.5 mm，上下兩顆按鈕頭只隔 5 mm，所有線材都要用焊的，直插杜邦線會蓋不起來。店家圖也沒有標內部深度，下單前最好先問清楚。如果不想焊線，選大一號的 150 × 100 × 70 會輕鬆很多。

## 小結

這次改裝讓我記住三件事：

- 換開發板前，先確認哪些腳位被 USB、啟動取樣或板載元件佔用；同一顆晶片，不同板子能用的腳位可能差很多
- 開不了機、網頁打不開這類問題，先一段一段縮小範圍：拔掉可疑的模組、用手機換個位置連線，比直接懷疑韌體快
- 保留彈性的寫法很划算：當初用虛擬燈頂替，後來加回 WS2812B 只改了一段 YAML；多台部署用 `packages`，改主檔四台就一起更新

完整的接線表、API 說明和開孔圖都放在 [GitHub 專案](https://github.com/libra819/ESP32C3_SuperMin_RC522_NFC-attendance-clock)裡，也感謝原作者 shihkefa 把打卡鐘開源出來。
