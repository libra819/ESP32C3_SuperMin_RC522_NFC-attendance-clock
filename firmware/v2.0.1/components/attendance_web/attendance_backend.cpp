// Backend connection: uploads attendance records, resolves unknown cards and
// registers card numbers through the API in backend/server.
#include "attendance_web.h"
#include <strings.h>
#include <algorithm>
#include <cctype>
#include <cstdlib>
#include <cstring>
#include <ctime>
#include <utility>
#include "esphome/components/json/json_util.h"
#include "esphome/core/log.h"

namespace esphome::attendance_web {
static const char *const TAG = "attendance_web.backend";
static constexpr uint32_t FEEDBACK_TIMEOUT_MS = 3000;
static constexpr uint32_t MAX_BACKOFF_MS = 60000;
static constexpr uint32_t EMPLOYEE_PAGE_SIZE = 10;  // A full page must fit BackendClient's response limit.
static constexpr uint32_t EMPLOYEE_RETRY_MS = 60000;
static constexpr uint32_t SEQUENCE_MARKER = 0x53455131U;

static const char *status_code_for(uint8_t action) {
  static const char *const CODES[] = {"out", "in", "overtime_in", "overtime_out"};
  return action < 4 ? CODES[action] : "";
}

// Same FNV-1a as the log records, so stored UID hashes can be compared.
static uint32_t hash_bytes(const void *data, size_t length) {
  const auto *bytes = static_cast<const uint8_t *>(data);
  uint32_t hash = 2166136261U;
  while (length--) {
    hash ^= *bytes++;
    hash *= 16777619U;
  }
  return hash;
}

// The server column holds 20 characters: enough for a 7-byte UID with
// separators. It ignores separators when comparing, so longer UIDs drop them.
static std::string backend_card_number(const std::string &uid) {
  if (uid.size() <= 20)
    return uid;
  std::string compact;
  for (const char c : uid) {
    if (c != '-' && c != ':' && c != ' ')
      compact += c;
  }
  return compact;
}

// The reader reports "74-10-37-94"; the server may hold the same card as
// "74103794" or "74:10:37:94". Cards too long for the Flash layout become "".
static std::string reader_card_number(const std::string &card) {
  std::string compact, uid;
  for (const char c : card) {
    if (c != '-' && c != ':' && c != ' ')
      compact += static_cast<char>(toupper(static_cast<unsigned char>(c)));
  }
  for (size_t i = 0; i < compact.size(); i++) {
    if (i > 0 && i % 2 == 0)
      uid += '-';
    uid += compact[i];
  }
  return uid.size() < sizeof(Employee::uid) - 1 ? uid : "";
}

static std::string punch_body(const char *field, const std::string &value, uint8_t action, uint32_t timestamp) {
  const time_t time = timestamp;
  struct tm utc {};
  gmtime_r(&time, &utc);
  char text[32];
  strftime(text, sizeof(text), "%Y-%m-%dT%H:%M:%SZ", &utc);
  return std::string("{\"") + field + "\":" + backend_json_quote(value) + ",\"status\":\"" + status_code_for(action) +
         "\",\"punch_time\":\"" + text + "\"}";
}

static void copy_utf8(char *target, size_t size, const std::string &value) {
  size_t length = std::min(value.size(), size - 1);
  while (length > 0 && length < value.size() && (static_cast<uint8_t>(value[length]) & 0xC0U) == 0x80U)
    length--;
  memset(target, 0, size);
  memcpy(target, value.data(), length);
}

// ---- Settings ----

void AttendanceWeb::set_default_backend(bool https, const std::string &host, uint16_t port, const std::string &path,
                                        const std::string &api_key) {
  backend_config_.https = https;
  backend_config_.host = host;
  backend_config_.port = port;
  backend_config_.api_key = api_key;
  normalize_backend_path(path, &backend_config_.path);
  backend_config_.enabled = !host.empty() && !api_key.empty();
}

void AttendanceWeb::setup_backend_() {
  backend_config_pref_ = global_preferences->make_preference<BackendConfigStore>(0xA771E041, true);
  backend_sync_pref_ = global_preferences->make_preference<BackendSyncStore>(0xA771E042, true);

  backend_trust_pref_ = global_preferences->make_preference<BackendTrustStore>(0xA771E043, true);

  BackendConfigStore config{};
  if (backend_config_pref_.load(&config) && config.magic == BACKEND_CONFIG_MAGIC &&
      config.version == BACKEND_STORE_VERSION && config.crc == hash_bytes(&config, offsetof(BackendConfigStore, crc))) {
    config.host[MAX_BACKEND_HOST] = config.path[MAX_BACKEND_PATH] = config.api_key[MAX_BACKEND_API_KEY] = '\0';
    backend_config_.enabled = config.enabled != 0;
    backend_config_.https = config.https != 0;
    backend_config_.port = config.port;
    backend_config_.host = config.host;
    backend_config_.path = config.path;
    backend_config_.api_key = config.api_key;
  }
  BackendTrustStore trust{};
  if (backend_trust_pref_.load(&trust) && trust.magic == BACKEND_TRUST_MAGIC &&
      trust.crc == hash_bytes(&trust, offsetof(BackendTrustStore, crc))) {
    trust.fingerprint[FINGERPRINT_LENGTH] = '\0';
    backend_config_.fingerprint = trust.fingerprint;
  }

  BackendSyncStore sync{};
  if (backend_sync_pref_.load(&sync) && sync.magic == BACKEND_SYNC_MAGIC && sync.version == BACKEND_STORE_VERSION &&
      sync.crc == hash_bytes(&sync, offsetof(BackendSyncStore, crc))) {
    backend_sync_ready_ = true;
    backend_rejected_ = sync.rejected;
    // Erasing the log restarts its numbering after a reboot.
    backend_last_sequence_ = std::min<uint64_t>(sync.last_sequence, next_log_sequence_ - 1);
  }
  start_backend_sync_();
}

// Records made before the backend was first enabled are not uploaded.
void AttendanceWeb::start_backend_sync_() {
  backend_verified_ = false;
  if (!backend_config_copy_().usable()) {
    LockGuard guard(backend_mutex_);
    sync_state_ = SYNC_IDLE;
    employees_message_ = "尚未取得";
    return;
  }
  if (!backend_sync_ready_)
    skip_backend_records_();
  backend_retry_count_ = 0;
  backend_next_attempt_ = millis();
  request_employee_sync_();
  backend_test_requested_ = true;
}

void AttendanceWeb::skip_backend_records_() {
  backend_last_sequence_ = next_log_sequence_ - 1;
  backend_sync_ready_ = true;
  save_backend_sync_();
}

void AttendanceWeb::save_backend_sync_() {
  BackendSyncStore store{};
  store.magic = BACKEND_SYNC_MAGIC;
  store.version = BACKEND_STORE_VERSION;
  store.last_sequence = backend_last_sequence_;
  store.rejected = backend_rejected_;
  store.crc = hash_bytes(&store, offsetof(BackendSyncStore, crc));
  if (!backend_sync_pref_.save(&store))
    ESP_LOGW(TAG, "Upload position was not saved; records may be sent again after a reboot");
}

BackendConfig AttendanceWeb::backend_config_copy_() {
  LockGuard guard(backend_mutex_);
  return backend_config_;
}

void AttendanceWeb::set_backend_message_(bool ok, const std::string &message) {
  LockGuard guard(backend_mutex_);
  backend_ok_ = ok;
  backend_message_ = message;
}

uint32_t AttendanceWeb::backend_pending_count_() const {
  if (!backend_sync_ready_ || next_log_sequence_ <= backend_last_sequence_ + 1)
    return 0;
  return static_cast<uint32_t>(next_log_sequence_ - 1 - backend_last_sequence_);
}

bool AttendanceWeb::reject_while_pending_(AsyncWebServerRequest *request) {
  const uint32_t pending = backend_pending_count_();
  if (pending == 0 || !backend_config_copy_().usable())
    return false;
  send_json_(request, 409, "{\"error\":\"還有 " + std::to_string(pending) +
                               " 筆打卡尚未上傳到後端，資料未變更。請等待上傳完成，或先停用後端連線\"}");
  return true;
}

std::string AttendanceWeb::backend_status_text() {
  const bool connected = network_is_connected();
  LockGuard guard(backend_mutex_);
  if (!backend_config_.usable())
    return "未啟用";
  return connected ? backend_message_ : "等待網路連線";
}

std::string AttendanceWeb::backend_status_json_(bool brief) {
  const BackendConfig config = backend_config_copy_();
  const std::string state = backend_status_text();
  bool ok;
  std::string untrusted, employees, sync;
  {
    LockGuard guard(backend_mutex_);
    employees = employees_message_;
    static const char *const SYNC_STATES[] = {"idle", "running", "done", "failed"};
    sync = std::string("{\"state\":\"") + SYNC_STATES[sync_state_] + "\",\"request\":" + std::to_string(sync_request_) +
           ",\"received\":" + std::to_string(sync_received_) + ",\"total\":" + std::to_string(sync_total_) +
           ",\"finished_at\":\"" + sync_finished_at_ + "\"}";
    ok = backend_ok_;
    untrusted = untrusted_certificate_;
  }
  ok = ok && config.usable() && network_is_connected();
  std::string json = std::string("{\"enabled\":") + (config.enabled ? "true" : "false") +
                     ",\"ok\":" + (ok ? "true" : "false") + ",\"state\":" + backend_json_quote(state) +
                     ",\"untrusted_certificate\":\"" + untrusted + "\",\"employees\":" + backend_json_quote(employees) +
                     ",\"employee_sync\":" + sync +
                     ",\"pending\":" + std::to_string(backend_pending_count_()) +
                     ",\"rejected\":" + std::to_string(backend_rejected_);
  if (!brief) {
    // The API key itself is never sent back to the browser.
    json += std::string(",\"scheme\":\"") + (config.https ? "https" : "http") +
            "\",\"host\":" + backend_json_quote(config.host) + ",\"port\":" + std::to_string(config.port) +
            ",\"path\":" + backend_json_quote(config.path.empty() ? "/" : config.path) +
            ",\"api_key_set\":" + (config.api_key.empty() ? "false" : "true") +
            ",\"fingerprint\":\"" + config.fingerprint + "\"";
  }
  return json + "}";
}

void AttendanceWeb::set_backend_(AsyncWebServerRequest *request) {
  if (!authorize_post_(request))
    return;
  BackendConfig config;
  const std::string scheme = request_param_(request, "scheme");
  const std::string port = request_param_(request, "port");
  config.enabled = request_param_(request, "enabled") == "1";
  config.https = scheme == "https";
  config.host = request_param_(request, "host");
  config.api_key = request_param_(request, "api_key");
  if (config.api_key.empty())  // Left blank: keep the saved key.
    config.api_key = backend_config_copy_().api_key;
  char *end = nullptr;
  const unsigned long port_value = strtoul(port.c_str(), &end, 10);
  if ((scheme != "http" && scheme != "https") || *end != '\0' || port_value > 65535 ||
      !normalize_backend_path(request_param_(request, "path"), &config.path)) {
    send_json_(request, 400, "{\"error\":\"通訊協定、連接埠或路徑格式不正確\"}");
    return;
  }
  config.port = static_cast<uint16_t>(port_value);
  if (!normalize_fingerprint(request_param_(request, "fingerprint"), &config.fingerprint)) {
    send_json_(request, 400, "{\"error\":\"憑證指紋必須是 SHA-256，共 64 個十六進位字元\"}");
    return;
  }
  if ((config.enabled || !config.host.empty()) && !valid_backend_host(config.host)) {
    send_json_(request, 400, "{\"error\":\"主機名稱只能填網域名稱或 IPv4 位址，例如 192.168.1.10\"}");
    return;
  }
  if ((config.enabled || !config.api_key.empty()) && !valid_backend_api_key(config.api_key)) {
    send_json_(request, 400, "{\"error\":\"API 金鑰必須為 16～128 個半形字元，且不可包含空白\"}");
    return;
  }

  BackendConfigStore store{};
  store.magic = BACKEND_CONFIG_MAGIC;
  store.version = BACKEND_STORE_VERSION;
  store.enabled = config.enabled ? 1 : 0;
  store.https = config.https ? 1 : 0;
  store.port = config.port;
  memcpy(store.host, config.host.data(), config.host.size());
  memcpy(store.path, config.path.data(), config.path.size());
  memcpy(store.api_key, config.api_key.data(), config.api_key.size());
  store.crc = hash_bytes(&store, offsetof(BackendConfigStore, crc));
  BackendTrustStore trust{};
  trust.magic = BACKEND_TRUST_MAGIC;
  memcpy(trust.fingerprint, config.fingerprint.data(), config.fingerprint.size());
  trust.crc = hash_bytes(&trust, offsetof(BackendTrustStore, crc));
  if (!backend_trust_pref_.save(&trust) || !backend_config_pref_.save(&store)) {
    send_json_(request, 500, "{\"error\":\"後端設定無法保存到 Flash\"}");
    return;
  }
  {
    LockGuard guard(backend_mutex_);
    backend_config_ = config;
    backend_ok_ = false;
    untrusted_certificate_.clear();
    backend_message_ = "正在測試連線…";
  }
  settings_version_++;
  start_backend_sync_();
  ESP_LOGI(TAG, "Backend settings saved: %s, %s", config.enabled ? "enabled" : "disabled", config.base_url().c_str());
  send_json_(request, 200, "{\"ok\":true}");
}

void AttendanceWeb::request_backend_job_(AsyncWebServerRequest *request, std::atomic<bool> *flag) {
  if (!authorize_post_(request))
    return;
  if (!backend_config_copy_().usable()) {
    send_json_(request, 409, "{\"error\":\"請先啟用並儲存後端連線設定\"}");
    return;
  }
  if (!network_is_connected()) {
    send_json_(request, 409, "{\"error\":\"打卡鐘目前沒有網路連線\"}");
    return;
  }
  set_backend_message_(false, "處理中…");
  if (flag == &employees_requested_) {
    // The answer only means "started"; the status API reports when this request is done.
    send_json_(request, 200, "{\"ok\":true,\"request\":" + std::to_string(request_employee_sync_()) + "}");
    return;
  }
  *flag = true;
  send_json_(request, 200, "{\"ok\":true}");
}

// ---- Card reader ----

void AttendanceWeb::process_tag(const std::string &uid) {
  feedback_deferred_ = false;
  const bool ok = handle_tag(uid);
  if (!feedback_deferred_)
    feedback_ = ok ? FEEDBACK_SUCCESS : FEEDBACK_FAILURE;
}

uint8_t AttendanceWeb::take_feedback() {
  const uint8_t feedback = feedback_;
  feedback_ = FEEDBACK_NONE;
  return feedback;
}

// Reports the final outcome of a card without changing when it was presented.
void AttendanceWeb::finish_card_(uint8_t feedback, const std::string &uid, const std::string &name,
                                 const std::string &result) {
  feedback_ = feedback;
  last_result_ = name.empty() ? result : name + " " + result;
  const time_t presented_at = last_card_timestamp_;
  remember_card_result_(uid, name, result);
  if (presented_at > 0)
    last_card_timestamp_ = presented_at;
  ESP_LOGI(TAG, "%s", last_result_.c_str());
}

void AttendanceWeb::finish_card_offline_() {
  awaited_sequence_ = 0;
  feedback_ = FEEDBACK_SUCCESS;
  last_result_ += "（已存本機，待上傳）";
  last_card_result_ += "（待上傳）";
}

// Called after a card punch was stored. Waits briefly for the server's answer
// so the buzzer can report it.
void AttendanceWeb::await_backend_result_() {
  if (!backend_config_copy_().usable())
    return;
  if (!network_is_connected() || !backend_verified_ || backend_retry_count_ > 0) {
    finish_card_offline_();
    return;
  }
  awaited_sequence_ = next_log_sequence_ - 1;
  awaited_since_ = millis();
  feedback_deferred_ = true;
}

// The device does not know this card, so only the server can tell whose it is.
// Returns false when the backend is not in use.
bool AttendanceWeb::punch_unknown_card_(const std::string &uid, uint8_t action, uint32_t timestamp) {
  if (!backend_config_copy_().usable())
    return false;
  if (!network_is_connected()) {
    last_result_ = "未登記卡片，離線時無法向後端查詢：" + uid;
    remember_card_result_(uid, "", "未登記卡片，離線時無法向後端查詢");
    return true;
  }
  if (!direct_uid_.empty()) {
    if (uid == direct_uid_)
      feedback_deferred_ = true;
    else
      last_result_ = "前一張卡仍在查詢，請稍後再刷";
    return true;
  }
  direct_uid_ = uid;
  direct_action_ = action;
  direct_timestamp_ = timestamp;
  feedback_deferred_ = true;
  last_result_ = "正在向後端查詢卡片：" + uid;
  remember_card_result_(uid, "", "正在向後端查詢");
  return true;
}

void AttendanceWeb::finish_unknown_card_(const std::string &result) {
  if (direct_uid_.empty())
    return;
  const std::string uid = std::move(direct_uid_);
  direct_uid_.clear();
  finish_card_(FEEDBACK_FAILURE, uid, "", result);
}

// Keeps a local copy so the card also works while the server is unreachable.
int AttendanceWeb::cache_employee_(const std::string &code, const std::string &name, const std::string &uid) {
  if (code.empty() || code.size() >= sizeof(Employee::code) || name.empty() || uid.size() >= sizeof(Employee::uid))
    return -1;
  int slot = -1, free_slot = -1;
  for (size_t i = 0; i < MAX_EMPLOYEES && slot < 0; i++) {
    if (strcasecmp(code.c_str(), employees_[i].code) == 0)
      slot = static_cast<int>(i);
    else if (free_slot < 0 && employees_[i].name[0] == '\0')
      free_slot = static_cast<int>(i);
  }
  if (slot < 0)
    slot = free_slot;
  if (slot < 0) {
    ESP_LOGW(TAG, "Employee list is full; %s cannot punch while offline", code.c_str());
    return -1;
  }
  const Employee previous = employees_[slot];
  Employee &employee = employees_[slot];
  employee.id = static_cast<uint16_t>(slot + 1);
  employee.active = 1;
  copy_utf8(employee.code, sizeof(employee.code), code);
  copy_utf8(employee.name, sizeof(employee.name), name);
  copy_utf8(employee.uid, sizeof(employee.uid), uid);
  if (!save_employees_()) {
    employees_[slot] = previous;
    return -1;
  }
  return slot;
}

// ---- Employee download (main loop) ----

uint32_t AttendanceWeb::request_employee_sync_() {
  LockGuard guard(backend_mutex_);
  sync_state_ = SYNC_RUNNING;
  sync_received_ = sync_total_ = 0;
  employees_message_ = "正在取得員工資料";
  employees_requested_ = true;
  return ++sync_request_;
}

// Replaces "processing" once the employee download has an answer. A message that
// already reports a working connection is kept.
void AttendanceWeb::clear_backend_processing_(bool ok, const std::string &message) {
  LockGuard guard(backend_mutex_);
  if (backend_ok_ || register_all_requested_)
    return;
  backend_ok_ = ok;
  backend_message_ = message;
}

void AttendanceWeb::restart_employee_sync_(uint32_t delay, const std::string &message, bool failed) {
  staged_employees_.reset();
  employees_next_attempt_ = millis() + delay;
  ESP_LOGW(TAG, "%s; next attempt in %u s", message.c_str(), (unsigned) (delay / 1000U));
  LockGuard guard(backend_mutex_);
  if (employees_requested_)  // A newer request has not started yet.
    return;
  sync_state_ = failed ? SYNC_FAILED : SYNC_RUNNING;
  sync_received_ = sync_total_ = 0;
  employees_message_ = failed ? message + "；稍後自動重試" : message;
}

// The server decides names, cards and who is active. Two things stay local: a
// card the server does not know yet, and employees the server does not have.
void AttendanceWeb::stage_employee_(const std::string &code, const std::string &name, const std::string &card,
                                    bool active) {
  auto &staged = *staged_employees_;
  int slot = -1, free_slot = -1;
  for (size_t i = 0; i < MAX_EMPLOYEES && slot < 0; i++) {
    if (strcasecmp(code.c_str(), staged[i].code) == 0 && !code.empty())
      slot = static_cast<int>(i);
    else if (free_slot < 0 && staged[i].name[0] == '\0')
      free_slot = static_cast<int>(i);
  }
  if (!active) {
    if (slot >= 0)
      staged[slot].active = 0;
    return;
  }
  if (code.empty() || code.size() >= sizeof(Employee::code) || name.empty()) {
    staged_skipped_++;
    return;
  }
  const std::string uid = reader_card_number(card);
  if (slot < 0) {
    slot = free_slot;
    if (slot < 0) {
      staged_skipped_++;
      if (uid.empty() || staged_without_card_.none())
        return;
      slot = 0;
      while (!staged_without_card_[slot])
        slot++;
    }
    staged[slot] = Employee{};
    staged_without_card_[slot] = uid.empty();
  }
  Employee &employee = staged[slot];
  employee.id = static_cast<uint16_t>(slot + 1);
  employee.active = 1;
  copy_utf8(employee.code, sizeof(employee.code), code);
  copy_utf8(employee.name, sizeof(employee.name), name);
  if (uid.empty())
    return;
  for (auto &other : staged) {  // A card belongs to one person.
    if (uid == other.uid)
      memset(other.uid, 0, sizeof(other.uid));
  }
  copy_utf8(employee.uid, sizeof(employee.uid), uid);
}

void AttendanceWeb::handle_employee_page_(const BackendResponse &response) {
  if (!staged_employees_)
    return;
  if (response.status == 0) {
    restart_employee_sync_(0, "取得員工資料時連線中斷", true);
    schedule_backend_retry_("連線失敗：主機沒有回應");
    return;
  }
  // Employees edited on the device meanwhile would be overwritten: start over.
  if (staged_generation_ != employee_generation_) {
    restart_employee_sync_(1000, "本機員工資料有變更，重新取得中", false);
    return;
  }
  uint32_t total = 0, count = 0;
  bool valid = false;
  json::parse_json(response.body, [&](JsonObject root) -> bool {
    const auto text = [](JsonVariant value) -> std::string {
      return value.is<const char *>() ? value.as<const char *>() : "";
    };
    if (response.status != 200 || !root["items"].is<JsonArray>() || !root["total"].is<uint32_t>())
      return false;
    total = root["total"].as<uint32_t>();
    valid = true;
    if (staged_offset_ > 0 && total != staged_total_)
      return true;
    const JsonArray items = root["items"].as<JsonArray>();
    for (JsonObject item : items) {
      count++;
      stage_employee_(text(item["employee_no"]), text(item["employee_name"]), text(item["card_number"]),
                      item["is_active"].is<bool>() && item["is_active"].as<bool>());
    }
    return true;
  });
  if (!valid) {
    const std::string status = "後端回應 HTTP " + std::to_string(response.status);
    restart_employee_sync_(EMPLOYEE_RETRY_MS,
                           response.status == 404 ? "後端沒有員工清單功能，請更新後端程式" : "取得失敗：" + status, true);
    // Older servers lack the employee list but still accept punches.
    if (response.status == 200 || response.status == 404)
      clear_backend_processing_(true, "連線正常");
    else
      clear_backend_processing_(false, "連線失敗：" + status);
    return;
  }
  // Someone was added or removed between pages, so a page may have been missed.
  if ((staged_offset_ > 0 && total != staged_total_) || (count == 0 && staged_offset_ < total)) {
    restart_employee_sync_(5000, "後端員工資料有變更，重新取得中", false);
    return;
  }
  staged_total_ = total;
  staged_offset_ += count;
  {
    LockGuard guard(backend_mutex_);
    if (!employees_requested_) {
      sync_received_ = staged_offset_;
      sync_total_ = total;
    }
  }
  if (staged_offset_ >= total)
    commit_employees_();
}

void AttendanceWeb::commit_employees_() {
  // Unchanged data is not rewritten, which spares the Flash on every start.
  if (memcmp(staged_employees_->data(), employees_.data(), sizeof(employees_)) != 0) {
    std::swap(*staged_employees_, employees_);
    if (!save_employees_()) {
      std::swap(*staged_employees_, employees_);
      restart_employee_sync_(EMPLOYEE_RETRY_MS, "員工資料無法保存到 Flash", true);
      clear_backend_processing_(true, "連線正常");
      return;
    }
  }
  staged_employees_.reset();
  employees_due_ = false;
  ESPTime now = effective_now_();
  const std::string finished_at = now.is_valid() ? now.strftime("%Y-%m-%d %H:%M:%S") : "";
  std::string message = (finished_at.empty() ? "已更新完成" : "已於 " + finished_at + " 更新完成") + "，後端共 " + std::to_string(staged_total_) + " 位";
  if (staged_skipped_ > 0)
    message += "；" + std::to_string(staged_skipped_) + " 位未存入本機（上限 100 位，工號最多 16 字元）";
  ESP_LOGI(TAG, "%s", message.c_str());
  clear_backend_processing_(true, "連線正常");
  LockGuard guard(backend_mutex_);
  sync_finished_at_ = finished_at;
  if (employees_requested_)  // A newer request has not started yet.
    return;
  sync_state_ = SYNC_DONE;
  employees_message_ = message;
}

// ---- Request scheduling (main loop) ----

void AttendanceWeb::loop_backend_() {
  const uint32_t now = millis();
  if (awaited_sequence_ != 0 && now - awaited_since_ >= FEEDBACK_TIMEOUT_MS)
    finish_card_offline_();
  BackendResponse response;
  if (backend_client_.take(&response))
    handle_backend_response_(response);
  if (backend_client_.busy())
    return;

  const BackendConfig config = backend_config_copy_();
  if (!config.usable() || !network_is_connected() || import_in_progress_) {
    finish_unknown_card_("無法向後端查詢，打卡未記錄");
    return;
  }

  if (employees_requested_.exchange(false)) {
    staged_employees_.reset();
    employees_due_ = true;
    employees_next_attempt_ = now;
  }
  const bool attempt_due = static_cast<int32_t>(now - backend_next_attempt_) >= 0;
  BackendRequest request;
  request.api_key = config.api_key;
  request.fingerprint = config.fingerprint;
  const std::string base = config.base_url();
  if (!direct_uid_.empty()) {
    backend_job_ = JOB_DIRECT;
    request.method = "POST";
    request.url = base + "/v1/attendance";
    request.body = punch_body("card_number", backend_card_number(direct_uid_), direct_action_, direct_timestamp_);
  } else if (backend_test_requested_.exchange(false)) {
    backend_job_ = JOB_TEST;
    request.url = base + "/v1/connection";
  } else if (next_card_to_register_()) {
    const Employee &employee = employees_[register_slot_];
    backend_job_ = JOB_REGISTER;
    request.method = "PUT";
    request.url = base + "/v1/employees/" + backend_url_encode(employee.code) + "/card";
    request.body = "{\"card_number\":" + backend_json_quote(backend_card_number(employee.uid)) + "}";
  } else if (!attempt_due) {
    return;
  } else if (!backend_verified_ || backend_retry_count_ > 0) {
    // Records are only sent to a server that has identified itself as the API.
    backend_test_requested_ = true;
    return;
  } else if (employees_due_ && awaited_sequence_ == 0 && static_cast<int32_t>(now - employees_next_attempt_) >= 0) {
    // Comes before stored punches, but never keeps a person waiting at the reader.
    if (!staged_employees_) {
      staged_employees_ = std::make_unique<std::array<Employee, MAX_EMPLOYEES>>(employees_);
      staged_without_card_.reset();
      staged_generation_ = employee_generation_;
      staged_offset_ = staged_total_ = staged_skipped_ = 0;
      LockGuard guard(backend_mutex_);
      sync_state_ = SYNC_RUNNING;
      employees_message_ = "正在取得員工資料";
    }
    backend_job_ = JOB_EMPLOYEES;
    request.url = base + "/v1/employees?limit=" + std::to_string(EMPLOYEE_PAGE_SIZE) +
                  "&offset=" + std::to_string(staged_offset_);
  } else if (backend_pending_count_() > 0) {
    LogRecord record{};
    if (!next_pending_record_(&record))
      return;
    backend_job_ = JOB_RECORD;
    request.method = "POST";
    request.url = base + "/v1/attendance";
    const Employee &employee = employees_[record.employee_id - 1];
    // Administrator entries have no card, and a card replaced since the punch
    // no longer matches: both are sent by employee number.
    if (record.uid_hash != 0 && record.uid_hash == hash_bytes(employee.uid, strlen(employee.uid)))
      request.body = punch_body("card_number", backend_card_number(employee.uid), record.action, record.timestamp);
    else
      request.body = punch_body("employee_no", employee.code, record.action, record.timestamp);
  } else {
    return;
  }
  if (!backend_client_.start(std::move(request))) {
    backend_job_ = JOB_NONE;
    finish_unknown_card_("裝置記憶體不足，打卡未記錄");
    schedule_backend_retry_("裝置記憶體不足，無法連線");
  }
}

// Finds the oldest record that still has to be uploaded.
bool AttendanceWeb::next_pending_record_(LogRecord *record) {
  const uint64_t capacity = log_region_size_ / sizeof(LogRecord);
  bool moved = false, found = false;
  // Bounded, so a long run of unreadable records cannot stall the main loop.
  for (int attempt = 0; attempt < 64 && !found && backend_pending_count_() > 0; attempt++) {
    const uint64_t sequence = backend_last_sequence_ + 1;
    const uint64_t distance = next_log_sequence_ - sequence;
    if (distance > capacity) {  // Overwritten while the server was unreachable.
      backend_rejected_ += static_cast<uint32_t>(distance - capacity);
      backend_last_sequence_ = next_log_sequence_ - capacity - 1;
      moved = true;
      continue;
    }
    const uint32_t back = static_cast<uint32_t>(distance * sizeof(LogRecord)) % log_region_size_;
    const uint32_t offset = (write_offset_ + log_region_size_ - back) % log_region_size_;
    if (esp_partition_read(partition_, offset, record, sizeof(*record)) != ESP_OK)
      break;
    uint32_t marker = 0;
    uint64_t stored = 0;
    memcpy(&marker, record->padding, sizeof(marker));
    memcpy(&stored, record->padding + sizeof(marker), sizeof(stored));
    found = record->magic == LOG_MAGIC && record->crc == hash_bytes(record, sizeof(*record) - 4) &&
            marker == SEQUENCE_MARKER && stored == sequence && record->employee_id >= 1 &&
            record->employee_id <= MAX_EMPLOYEES && employees_[record->employee_id - 1].code[0] != '\0';
    if (found)
      break;
    ESP_LOGW(TAG, "Record %u was skipped: unreadable, or its employee was deleted", (unsigned) sequence);
    backend_rejected_++;
    backend_last_sequence_ = sequence;
    moved = true;
  }
  if (moved)
    save_backend_sync_();
  return found;
}

bool AttendanceWeb::next_card_to_register_() {
  if (register_all_requested_.exchange(false)) {
    register_slots_.set();
    register_done_ = register_failed_ = 0;
  }
  if (register_slots_.none())
    return false;
  for (size_t i = 0; i < MAX_EMPLOYEES; i++) {
    const Employee &employee = employees_[i];
    if (register_slots_[i] && employee.active && employee.code[0] != '\0' && employee.uid[0] != '\0') {
      if (strlen(employee.uid) < sizeof(employee.uid) - 1) {
        register_slot_ = static_cast<uint8_t>(i);
        return true;
      }
      // A 10-byte UID does not fit the Flash layout and was cut off when stored.
      register_failed_++;
      register_problem_ = std::string(employee.name) + " 的卡號過長，請直接在後端登記";
    }
    register_slots_.reset(i);
  }
  finish_registration_(true);
  return false;
}

// Called when a card was bound on the device.
void AttendanceWeb::register_card_(int slot) {
  if (!backend_config_copy_().usable())
    return;
  if (register_slots_.none())
    register_done_ = register_failed_ = 0;
  register_slots_.set(slot);
  last_result_ += network_is_connected() ? "，正在登記到後端" : "；連上網路後會登記到後端";
}

void AttendanceWeb::finish_registration_(bool reachable) {
  std::string summary = "卡號登記到後端：成功 " + std::to_string(register_done_) + "、失敗 " +
                        std::to_string(register_failed_);
  if (register_done_ + register_failed_ == 0)
    summary = "本機沒有已綁定的卡號，不需登記";
  if (!register_problem_.empty())
    summary += "；最後錯誤：" + register_problem_;
  register_problem_.clear();
  last_result_ = summary;
  set_backend_message_(reachable, summary);
}

// ---- Responses (main loop) ----

void AttendanceWeb::schedule_backend_retry_(const std::string &reason) {
  const uint32_t delay = std::min<uint32_t>(5000U << std::min<uint32_t>(backend_retry_count_, 4U), MAX_BACKOFF_MS);
  backend_retry_count_++;
  backend_next_attempt_ = millis() + delay;
  set_backend_message_(false, reason);
  if (employees_due_) {
    LockGuard guard(backend_mutex_);
    sync_state_ = SYNC_FAILED;
    employees_message_ = reason + "；恢復連線後自動重新取得";
  }
  ESP_LOGW(TAG, "%s; next attempt in %u s", reason.c_str(), (unsigned) (delay / 1000U));
}

void AttendanceWeb::handle_backend_response_(const BackendResponse &response) {
  const BackendJob job = backend_job_;
  backend_job_ = JOB_NONE;
  {
    LockGuard guard(backend_mutex_);
    untrusted_certificate_ = response.untrusted_certificate;
  }
  if (job == JOB_EMPLOYEES) {
    handle_employee_page_(response);
    return;
  }

  // Only a JSON answer in the API's own format counts. A proxy error page, or a
  // main site that answers every URL with HTML, must never complete an upload.
  std::string error, code, employee_no, employee_name, database;
  bool has_record = false;
  const bool is_json = !response.body.empty() && json::parse_json(response.body, [&](JsonObject root) -> bool {
    const auto text = [](JsonVariant value) -> std::string {
      return value.is<const char *>() ? value.as<const char *>() : "";
    };
    error = text(root["error"]);
    code = text(root["code"]);
    database = text(root["database"]);
    JsonObject record = root["record"].is<JsonObject>() ? root["record"].as<JsonObject>() : root;
    has_record = record["record_id"].is<int64_t>();
    employee_no = text(record["employee_no"]);
    employee_name = text(record["employee_name"]);
    return true;
  });

  enum { ACCEPTED, DUPLICATE, REJECTED, UNAVAILABLE } outcome = UNAVAILABLE;
  const int status = response.status;
  const bool is_punch = job == JOB_RECORD || job == JOB_DIRECT;
  if (is_json) {
    if ((job == JOB_TEST && status == 200 && !database.empty()) ||
        (job == JOB_REGISTER && status == 200 && !employee_no.empty()) || (is_punch && status == 201 && has_record))
      outcome = ACCEPTED;
    else if (is_punch && status == 409 && code == "already_punched" && has_record)
      outcome = DUPLICATE;
    else if (job != JOB_TEST && !error.empty() && (status == 400 || status == 404 || status == 409))
      outcome = REJECTED;
  }

  std::string problem;
  if (outcome == REJECTED) {
    problem = error;
  } else if (outcome == UNAVAILABLE) {
    if (!response.untrusted_certificate.empty())
      problem = backend_config_copy_().fingerprint.empty() ? "連線失敗：伺服器憑證不受信任，請到系統設定確認"
                                                           : "連線失敗：伺服器憑證已變更，請到系統設定確認";
    else if (response.tls_failed)
      problem = "連線失敗：無法建立 https 連線，請檢查通訊協定與連接埠";
    else if (status == 0)
      problem = "連線失敗：主機沒有回應";
    else if (status == 401)
      problem = "連線失敗：API 金鑰不正確";
    else if (status >= 300 && status < 400)
      problem = "連線失敗：網址被重新導向，請檢查 http／https 設定";
    else if (status == 400 && error.empty())
      problem = "連線失敗：後端回應 HTTP 400，請檢查 http／https 設定與連接埠";
    else if (status == 404 || status < 300)
      problem = "連線失敗：找不到打卡 API，請檢查路徑";
    else
      problem = "連線失敗：後端回應 HTTP " + std::to_string(status) + (error.empty() ? "" : "，" + error);
    schedule_backend_retry_(problem);
  }
  if (outcome != UNAVAILABLE) {
    backend_retry_count_ = 0;
    backend_next_attempt_ = millis();
    if (job == JOB_TEST) {
      backend_verified_ = true;
      set_backend_message_(true, "連線正常（資料庫 " + database + "）");
    } else if (job == JOB_RECORD && outcome == REJECTED) {
      set_backend_message_(true, "連線正常；最近一筆遭拒：" + problem);
    } else if (is_punch) {
      set_backend_message_(true, "連線正常");
    }
  }

  if (job == JOB_DIRECT) {
    if (outcome == UNAVAILABLE) {
      finish_unknown_card_("後端無法確認，請再刷一次");
    } else if (outcome == REJECTED) {
      finish_unknown_card_(problem);
    } else {
      const std::string uid = std::move(direct_uid_);
      direct_uid_.clear();
      const std::string label = attendance_action_label(direct_action_);
      const int slot = cache_employee_(employee_no, employee_name, uid);
      if (outcome == DUPLICATE) {
        finish_card_(FEEDBACK_DUPLICATE, uid, employee_name, "先前已打過" + label + "卡，未重複記錄");
        return;
      }
      const bool caught_up = backend_pending_count_() == 0;
      if (slot >= 0 &&
          append_log_(employees_[slot].id, direct_action_, hash_bytes(uid.data(), uid.size()), direct_timestamp_) &&
          caught_up) {
        backend_last_sequence_ = next_log_sequence_ - 1;  // The server already has this one.
        save_backend_sync_();
      }
      finish_card_(FEEDBACK_SUCCESS, uid, employee_name, label + "成功");
    }
  } else if (job == JOB_RECORD) {
    if (outcome == UNAVAILABLE) {
      if (awaited_sequence_ != 0)
        finish_card_offline_();
      return;
    }
    if (backend_pending_count_() == 0)  // Skipped by a restore while in flight.
      return;
    backend_last_sequence_++;
    if (outcome == REJECTED) {
      backend_rejected_++;
      ESP_LOGW(TAG, "Record %u was rejected: %s", (unsigned) backend_last_sequence_, problem.c_str());
    }
    save_backend_sync_();
    if (awaited_sequence_ != backend_last_sequence_)
      return;
    awaited_sequence_ = 0;
    const std::string uid = last_card_uid_, name = last_card_employee_, result = last_card_result_;
    if (outcome == ACCEPTED)
      finish_card_(FEEDBACK_SUCCESS, uid, name, result);
    else if (outcome == DUPLICATE)
      finish_card_(FEEDBACK_DUPLICATE, uid, name, "先前已打過相同類型的卡，後端未重複記錄");
    else
      finish_card_(FEEDBACK_FAILURE, uid, name, "後端拒絕：" + problem);
  } else if (job == JOB_REGISTER) {
    register_slots_.reset(register_slot_);
    if (outcome == ACCEPTED) {
      register_done_++;
      staged_employees_.reset();  // Pages read before this still hold the old card.
    } else {
      register_failed_++;
      problem = std::string(employees_[register_slot_].name) + " " + problem;
      ESP_LOGW(TAG, "Card was not registered: %s", problem.c_str());
    }
    if (outcome == UNAVAILABLE)  // The remaining cards would fail the same way.
      register_slots_.reset();
    if (outcome != ACCEPTED)
      register_problem_ = problem;
    if (register_slots_.none())
      finish_registration_(outcome != UNAVAILABLE);
  }
}
}  // namespace esphome::attendance_web
