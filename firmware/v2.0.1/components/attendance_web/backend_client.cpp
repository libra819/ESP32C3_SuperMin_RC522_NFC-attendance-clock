#include "backend_client.h"
#include <utility>
#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "esp_tls_errors.h"
#include "esphome/core/log.h"
#include "mbedtls/sha256.h"
#include "mbedtls/ssl.h"
#include "mbedtls/x509_crt.h"

namespace esphome::attendance_web {
static const char *const TAG = "attendance_web.backend";
static constexpr int HTTP_TIMEOUT_MS = 5000;
static constexpr size_t MAX_RESPONSE_BYTES = 4096;
static const char HEX_DIGITS[] = "0123456789ABCDEF";

// Used only by the single worker task. esp_http_client hands the attach
// callback nothing but the TLS configuration, hence the file-level state.
static std::string expected_fingerprint;
static std::string seen_fingerprint;

static int verify_fingerprint(void *, mbedtls_x509_crt *certificate, int depth, uint32_t *flags) {
  if (depth > 0) {  // Issuers do not matter: the server's own certificate decides.
    *flags = 0;
    return 0;
  }
  uint8_t digest[32];
  const int error = mbedtls_sha256(certificate->raw.p, certificate->raw.len, digest, 0);
  if (error != 0)
    return error;
  seen_fingerprint.clear();
  for (const uint8_t byte : digest) {
    seen_fingerprint += HEX_DIGITS[byte >> 4];
    seen_fingerprint += HEX_DIGITS[byte & 0x0F];
  }
  // An exact match also settles host name and dates; the handshake still
  // proves that the server holds the matching private key.
  if (!expected_fingerprint.empty() && seen_fingerprint == expected_fingerprint)
    *flags = 0;
  else
    *flags |= MBEDTLS_X509_BADCERT_NOT_TRUSTED;
  return 0;
}

static esp_err_t attach_fingerprint_check(void *config) {
  static mbedtls_x509_crt no_authorities;  // Required to be set, deliberately empty.
  auto *ssl_config = static_cast<mbedtls_ssl_config *>(config);
  mbedtls_x509_crt_init(&no_authorities);
  mbedtls_ssl_conf_authmode(ssl_config, MBEDTLS_SSL_VERIFY_REQUIRED);
  mbedtls_ssl_conf_ca_chain(ssl_config, &no_authorities, nullptr);
  mbedtls_ssl_conf_verify(ssl_config, verify_fingerprint, nullptr);
  return ESP_OK;
}

std::string BackendConfig::base_url() const {
  std::string url = this->https ? "https://" : "http://";
  url += this->host;
  if (this->port != 0)
    url += ":" + std::to_string(this->port);
  return url + this->path;
}

static bool is_alnum(char c) { return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'); }

bool valid_backend_host(const std::string &host) {
  if (host.empty() || host.size() > MAX_BACKEND_HOST || !is_alnum(host.front()) || !is_alnum(host.back()))
    return false;
  for (const char c : host) {
    if (!is_alnum(c) && c != '.' && c != '-' && c != '_')
      return false;
  }
  return true;
}

bool normalize_backend_path(const std::string &input, std::string *output) {
  size_t begin = 0, end = input.size();
  while (begin < end && input[begin] == '/')
    begin++;
  while (end > begin && input[end - 1] == '/')
    end--;
  std::string path;
  if (end > begin)
    path = "/" + input.substr(begin, end - begin);
  if (path.size() > MAX_BACKEND_PATH)
    return false;
  for (const char c : path) {
    if (!is_alnum(c) && c != '/' && c != '.' && c != '_' && c != '~' && c != '-')
      return false;
  }
  *output = path;
  return true;
}

bool valid_backend_api_key(const std::string &key) {
  if (key.size() < MIN_BACKEND_API_KEY || key.size() > MAX_BACKEND_API_KEY)
    return false;
  for (const unsigned char c : key) {
    if (c < 0x21U || c > 0x7EU)
      return false;
  }
  return true;
}

bool normalize_fingerprint(const std::string &input, std::string *output) {
  std::string hex;
  for (const char c : input) {
    if (c == ':' || c == ' ')
      continue;
    const char upper = c >= 'a' && c <= 'f' ? static_cast<char>(c - 'a' + 'A') : c;
    if (!((upper >= '0' && upper <= '9') || (upper >= 'A' && upper <= 'F')))
      return false;
    hex += upper;
  }
  if (!hex.empty() && hex.size() != FINGERPRINT_LENGTH)
    return false;
  *output = hex;
  return true;
}

std::string backend_url_encode(const std::string &value) {
  std::string out;
  for (const char c : value) {
    if (is_alnum(c) || c == '-' || c == '_' || c == '.' || c == '~') {
      out += c;
    } else {
      const auto byte = static_cast<uint8_t>(c);
      out += '%';
      out += HEX_DIGITS[byte >> 4];
      out += HEX_DIGITS[byte & 0x0F];
    }
  }
  return out;
}

std::string backend_json_quote(const std::string &value) {
  std::string out = "\"";
  for (const char c : value) {
    if (c == '"' || c == '\\')
      out += '\\';
    if (static_cast<uint8_t>(c) >= 0x20)
      out += c;
  }
  return out + "\"";
}

bool BackendClient::start(BackendRequest request) {
  if (this->busy())
    return false;
  // TLS handshakes need a larger stack than the main loop can spare.
  if (this->task_ == nullptr && xTaskCreate(task_main_, "att_backend", 8192, this, 1, &this->task_) != pdPASS) {
    this->task_ = nullptr;
    ESP_LOGE(TAG, "Not enough memory to start the backend task");
    return false;
  }
  this->request_ = std::move(request);
  this->state_.store(RUNNING, std::memory_order_release);
  xTaskNotifyGive(this->task_);
  return true;
}

bool BackendClient::take(BackendResponse *response) {
  if (this->state_.load(std::memory_order_acquire) != DONE)
    return false;
  *response = std::move(this->response_);
  this->request_ = BackendRequest{};
  this->response_ = BackendResponse{};
  this->state_.store(IDLE, std::memory_order_release);
  return true;
}

void BackendClient::task_main_(void *self) {
  auto *client = static_cast<BackendClient *>(self);
  while (true) {
    ulTaskNotifyTake(pdTRUE, portMAX_DELAY);
    if (client->state_.load(std::memory_order_acquire) != RUNNING)
      continue;
    client->perform_();
    client->state_.store(DONE, std::memory_order_release);
  }
}

void BackendClient::perform_() {
  esp_http_client_config_t config{};
  config.url = this->request_.url.c_str();
  config.timeout_ms = HTTP_TIMEOUT_MS;
  // A redirect would resend the API key to wherever the server points.
  config.disable_auto_redirect = true;
  expected_fingerprint = this->request_.fingerprint;
  seen_fingerprint.clear();
  const bool pinned = !expected_fingerprint.empty();
  config.crt_bundle_attach = pinned ? attach_fingerprint_check : esp_crt_bundle_attach;
  esp_http_client_handle_t http = esp_http_client_init(&config);
  if (http == nullptr)
    return;
  this->exchange_(http);
  esp_http_client_cleanup(http);
  if (!this->response_.tls_failed)
    return;

  if (!pinned) {
    // Look at the refused certificate so the administrator can decide to trust
    // it. With nothing expected the handshake is always refused, so neither the
    // request nor the API key is sent.
    config.crt_bundle_attach = attach_fingerprint_check;
    http = esp_http_client_init(&config);
    if (http == nullptr)
      return;
    esp_http_client_open(http, 0);
    esp_http_client_cleanup(http);
  }
  if (seen_fingerprint != expected_fingerprint)
    this->response_.untrusted_certificate = seen_fingerprint;
}

void BackendClient::exchange_(void *handle) {
  auto *http = static_cast<esp_http_client_handle_t>(handle);
  const std::string &method = this->request_.method;
  esp_http_client_set_method(http, method == "POST"  ? HTTP_METHOD_POST
                                   : method == "PUT" ? HTTP_METHOD_PUT
                                                     : HTTP_METHOD_GET);
  esp_http_client_set_header(http, "X-API-Key", this->request_.api_key.c_str());
  esp_http_client_set_header(http, "Accept", "application/json");
  const std::string &body = this->request_.body;
  const int body_size = static_cast<int>(body.size());
  if (body_size > 0)
    esp_http_client_set_header(http, "Content-Type", "application/json");

  const esp_err_t error = esp_http_client_open(http, body_size);
  if (error != ESP_OK) {
    const esp_err_t tls_error = esp_http_client_get_and_clear_last_tls_error(http, nullptr, nullptr);
    this->response_.tls_failed = tls_error == ESP_ERR_MBEDTLS_SSL_HANDSHAKE_FAILED;
    ESP_LOGW(TAG, "Cannot connect: %s (%s)", esp_err_to_name(error), esp_err_to_name(tls_error));
  } else if (body_size > 0 && esp_http_client_write(http, body.data(), body_size) != body_size) {
    ESP_LOGW(TAG, "Request could not be sent");
  } else if (esp_http_client_fetch_headers(http) < 0) {
    ESP_LOGW(TAG, "No response from the server");
  } else {
    char buffer[256];
    int received;
    while ((received = esp_http_client_read(http, buffer, sizeof(buffer))) > 0 &&
           this->response_.body.size() < MAX_RESPONSE_BYTES)
      this->response_.body.append(buffer, received);
    // An interrupted body stays status 0, so the request is retried.
    if (received >= 0)
      this->response_.status = esp_http_client_get_status_code(http);
  }
}
}  // namespace esphome::attendance_web
