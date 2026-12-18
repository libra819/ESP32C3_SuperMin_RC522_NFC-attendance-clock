#pragma once
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <string>
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

namespace esphome::attendance_web {
static constexpr uint32_t BACKEND_CONFIG_MAGIC = 0x42434647;
static constexpr uint32_t BACKEND_SYNC_MAGIC = 0x4253594E;
static constexpr uint32_t BACKEND_TRUST_MAGIC = 0x42545253;
static constexpr uint16_t BACKEND_STORE_VERSION = 1;
static constexpr size_t MAX_BACKEND_HOST = 64;
static constexpr size_t MAX_BACKEND_PATH = 32;
static constexpr size_t MIN_BACKEND_API_KEY = 16;
static constexpr size_t MAX_BACKEND_API_KEY = 128;
static constexpr size_t FINGERPRINT_LENGTH = 64;  // SHA-256 in hexadecimal

struct BackendConfig {
  bool enabled{false};
  bool https{false};
  uint16_t port{0};  // 0 = the scheme's default port
  std::string host;
  std::string path{"/api"};  // "" or "/api"; must match BASE_PATH on the server
  std::string api_key;
  // Upper-case SHA-256 of the one server certificate to trust, for self-signed
  // and private-CA servers. Empty = verify against the public CAs.
  std::string fingerprint;

  bool usable() const { return this->enabled && !this->host.empty() && !this->api_key.empty(); }
  std::string base_url() const;
};

struct __attribute__((packed)) BackendConfigStore {
  uint32_t magic;
  uint16_t version;
  uint8_t enabled;
  uint8_t https;
  uint16_t port;
  char host[MAX_BACKEND_HOST + 1];
  char path[MAX_BACKEND_PATH + 1];
  char api_key[MAX_BACKEND_API_KEY + 1];
  uint32_t crc;
};

struct __attribute__((packed)) BackendTrustStore {
  uint32_t magic;
  char fingerprint[FINGERPRINT_LENGTH + 1];
  uint32_t crc;
};

// Upload position in the attendance log. Every record with a larger insertion
// sequence is still waiting; the log itself is the offline queue.
struct __attribute__((packed)) BackendSyncStore {
  uint32_t magic;
  uint16_t version;
  uint16_t reserved;
  uint64_t last_sequence;
  uint32_t rejected;
  uint32_t crc;
};

bool valid_backend_host(const std::string &host);
// Accepts "/", "api" or "/api/" and stores "" or "/api".
bool normalize_backend_path(const std::string &input, std::string *output);
bool valid_backend_api_key(const std::string &key);
// Accepts 64 hex digits, optionally separated by ":" or spaces; "" is valid.
bool normalize_fingerprint(const std::string &input, std::string *output);
std::string backend_url_encode(const std::string &value);
std::string backend_json_quote(const std::string &value);

struct BackendRequest {
  std::string method{"GET"};
  std::string url;
  std::string api_key;
  std::string fingerprint;
  std::string body;
};
struct BackendResponse {
  int status{0};  // 0 = no complete HTTP response was received
  std::string body;
  bool tls_failed{false};
  std::string untrusted_certificate;  // Fingerprint of a certificate that was refused
};

// Runs one HTTP request at a time on its own task, so a slow or unreachable
// server never blocks card reading. Called only from the main loop.
class BackendClient {
 public:
  bool busy() const { return this->state_.load(std::memory_order_acquire) != IDLE; }
  bool start(BackendRequest request);
  bool take(BackendResponse *response);

 protected:
  enum State : uint8_t { IDLE, RUNNING, DONE };
  static void task_main_(void *self);
  void perform_();
  void exchange_(void *http);
  std::atomic<uint8_t> state_{IDLE};
  TaskHandle_t task_{nullptr};
  // Owned by the worker while RUNNING and by the main loop otherwise.
  BackendRequest request_;
  BackendResponse response_;
};
}  // namespace esphome::attendance_web
