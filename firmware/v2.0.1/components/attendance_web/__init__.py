import gzip
import hashlib
from pathlib import Path
import re

import esphome.codegen as cg
import esphome.config_validation as cv
from esphome.components import esp32, light, time, wifi
from esphome.const import CONF_ID, CONF_RAW_DATA_ID

DEPENDENCIES = ["esp32", "web_server_base", "time", "light", "wifi"]
AUTO_LOAD = ["json"]

attendance_ns = cg.esphome_ns.namespace("attendance_web")
AttendanceWeb = attendance_ns.class_("AttendanceWeb", cg.Component)
CONF_TIME_ID = "time_id"
CONF_HARDWARE_RTC_ID = "hardware_rtc_id"
CONF_STATUS_LIGHT_ID = "status_light_id"
CONF_WIFI_ID = "wifi_id"
CONF_ADMIN_PASSWORD = "admin_password"
CONF_DEFAULT_SCHEDULE = "default_schedule"
CONF_BACKEND = "backend"
CONF_SCHEME = "scheme"
CONF_HOST = "host"
CONF_PORT = "port"
CONF_PATH = "path"
CONF_API_KEY = "api_key"

# Bit positions match the C++ action codes: 0 clock-out, 1 clock-in,
# 2 overtime clock-in, 3 overtime clock-out. The minute values are the
# built-in suggestions used for modes left out of default_schedule.
SCHEDULE_MODES = {
    "clock_in": (1, 0),
    "clock_out": (0, 14 * 60),
    "overtime_in": (2, 18 * 60),
    "overtime_out": (3, 22 * 60),
}
_TIME_RE = re.compile(r"^([01]?\d|2[0-3]):([0-5]\d)$")


def _time_of_day(value):
    # Unquoted 08:00 is read by YAML as a base-60 number, so require a string.
    if not isinstance(value, str):
        raise cv.Invalid('時間請加上引號並使用 HH:MM 格式，例如 "08:00"')
    match = _TIME_RE.match(value.strip())
    if not match:
        raise cv.Invalid(f'時間格式不正確：{value}，請使用 HH:MM，例如 "08:00"')
    return int(match.group(1)) * 60 + int(match.group(2))


def _validate_default_schedule(config):
    if not config:
        raise cv.Invalid("default_schedule 至少要設定一個模式的時間")
    seen = {}
    for key, minute in config.items():
        if minute in seen:
            raise cv.Invalid(f"{key} 與 {seen[minute]} 的切換時間相同，已啟用的模式不可設定相同時間")
        seen[minute] = key
    return config


DEFAULT_SCHEDULE_SCHEMA = cv.All(
    cv.Schema({cv.Optional(key): _time_of_day for key in SCHEDULE_MODES}),
    _validate_default_schedule,
)

_HOST_RE = re.compile(r"^[A-Za-z0-9]([A-Za-z0-9._-]{0,62}[A-Za-z0-9])?$")
_PATH_RE = re.compile(r"^[A-Za-z0-9._~/-]{0,32}$")


# The limits match backend_client.cpp, which validates the web page's settings.
def _backend_host(value):
    value = cv.string_strict(value).strip()
    if value and not _HOST_RE.match(value):
        raise cv.Invalid("host 只能填主機名稱或 IPv4 位址，不含 http:// 與路徑，例如 192.168.1.10")
    return value


def _backend_path(value):
    value = cv.string_strict(value).strip()
    if not _PATH_RE.match(value):
        raise cv.Invalid("path 格式不正確，例如 /api")
    return value


def _backend_api_key(value):
    value = cv.string_strict(value).strip()
    if value and not re.match(r"^[!-~]{16,128}$", value):
        raise cv.Invalid("api_key 必須為 16～128 個半形字元，且不可包含空白")
    return value


BACKEND_SCHEMA = cv.Schema({
    cv.Optional(CONF_SCHEME, default="http"): cv.one_of("http", "https", lower=True),
    # An empty host or api_key leaves the backend disabled.
    cv.Optional(CONF_HOST, default=""): _backend_host,
    cv.Optional(CONF_PORT, default=0): cv.int_range(min=0, max=65535),
    cv.Optional(CONF_PATH, default="/api"): _backend_path,
    cv.Optional(CONF_API_KEY, default=""): _backend_api_key,
})

CONFIG_SCHEMA = cv.Schema({
    cv.GenerateID(): cv.declare_id(AttendanceWeb),
    cv.GenerateID(CONF_RAW_DATA_ID): cv.declare_id(cg.uint8),
    cv.Required(CONF_TIME_ID): cv.use_id(time.RealTimeClock),
    cv.Required(CONF_HARDWARE_RTC_ID): cv.use_id(time.RealTimeClock),
    cv.Required(CONF_STATUS_LIGHT_ID): cv.use_id(light.LightState),
    cv.Required(CONF_WIFI_ID): cv.use_id(wifi.WiFiComponent),
    cv.Required(CONF_ADMIN_PASSWORD): cv.string_strict,
    # Factory schedule used until a schedule is saved from the web page.
    # Modes listed here are enabled; modes left out stay disabled.
    cv.Optional(CONF_DEFAULT_SCHEDULE): DEFAULT_SCHEDULE_SCHEMA,
    # Factory backend settings used until they are saved from the web page.
    cv.Optional(CONF_BACKEND): BACKEND_SCHEMA,
}).extend(cv.COMPONENT_SCHEMA)

async def to_code(config):
    var = cg.new_Pvariable(config[CONF_ID])
    await cg.register_component(var, config)
    # mtime=0 keeps the output identical between builds of an unchanged page.
    html = (Path(__file__).parent / "page.html").read_bytes().replace(b"\r\n", b"\n")
    page = gzip.compress(html, 9, mtime=0)
    # The ETag follows the content, so browsers fetch the page again only when it changed.
    etag = f'"{hashlib.sha256(html).hexdigest()[:16]}"'
    cg.add(var.set_page(cg.progmem_array(config[CONF_RAW_DATA_ID], list(page)), len(page), etag))
    rtc = await cg.get_variable(config[CONF_TIME_ID])
    cg.add(var.set_time(rtc))
    hardware_rtc = await cg.get_variable(config[CONF_HARDWARE_RTC_ID])
    cg.add(var.set_hardware_rtc(hardware_rtc))
    status_light = await cg.get_variable(config[CONF_STATUS_LIGHT_ID])
    cg.add(var.set_status_light(status_light))
    wifi_component = await cg.get_variable(config[CONF_WIFI_ID])
    cg.add(var.set_wifi(wifi_component))
    cg.add(var.set_admin_password(config[CONF_ADMIN_PASSWORD]))
    # ESPHome leaves the HTTP client and TLS out of the build unless a component
    # asks for them. Releases before request_http_client() only need the includes.
    if hasattr(esp32, "request_http_client"):
        esp32.request_http_client()
    else:
        esp32.include_builtin_idf_component("esp_http_client")
        esp32.include_builtin_idf_component("esp-tls")
    esp32.add_idf_sdkconfig_option("CONFIG_MBEDTLS_CERTIFICATE_BUNDLE", True)
    if backend := config.get(CONF_BACKEND):
        cg.add(var.set_default_backend(
            backend[CONF_SCHEME] == "https", backend[CONF_HOST], backend[CONF_PORT], backend[CONF_PATH],
            backend[CONF_API_KEY]))
    if CONF_DEFAULT_SCHEDULE in config:
        schedule = config[CONF_DEFAULT_SCHEDULE]
        mask = 0
        minutes = {}
        for key, (bit, fallback) in SCHEDULE_MODES.items():
            if key in schedule:
                mask |= 1 << bit
                minutes[key] = schedule[key]
            else:
                minutes[key] = fallback
        cg.add(var.set_default_mode_schedule(
            mask, minutes["clock_in"], minutes["clock_out"], minutes["overtime_in"], minutes["overtime_out"]))
