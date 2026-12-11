import re

import esphome.codegen as cg
import esphome.config_validation as cv
from esphome.components import light, time, wifi
from esphome.const import CONF_ID

DEPENDENCIES = ["web_server_base", "time", "light", "wifi"]

attendance_ns = cg.esphome_ns.namespace("attendance_web")
AttendanceWeb = attendance_ns.class_("AttendanceWeb", cg.Component)
CONF_TIME_ID = "time_id"
CONF_HARDWARE_RTC_ID = "hardware_rtc_id"
CONF_STATUS_LIGHT_ID = "status_light_id"
CONF_WIFI_ID = "wifi_id"
CONF_ADMIN_PASSWORD = "admin_password"
CONF_DEFAULT_SCHEDULE = "default_schedule"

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

CONFIG_SCHEMA = cv.Schema({
    cv.GenerateID(): cv.declare_id(AttendanceWeb),
    cv.Required(CONF_TIME_ID): cv.use_id(time.RealTimeClock),
    cv.Required(CONF_HARDWARE_RTC_ID): cv.use_id(time.RealTimeClock),
    cv.Required(CONF_STATUS_LIGHT_ID): cv.use_id(light.LightState),
    cv.Required(CONF_WIFI_ID): cv.use_id(wifi.WiFiComponent),
    cv.Required(CONF_ADMIN_PASSWORD): cv.string_strict,
    # Factory schedule used until a schedule is saved from the web page.
    # Modes listed here are enabled; modes left out stay disabled.
    cv.Optional(CONF_DEFAULT_SCHEDULE): DEFAULT_SCHEDULE_SCHEMA,
}).extend(cv.COMPONENT_SCHEMA)

async def to_code(config):
    var = cg.new_Pvariable(config[CONF_ID])
    await cg.register_component(var, config)
    rtc = await cg.get_variable(config[CONF_TIME_ID])
    cg.add(var.set_time(rtc))
    hardware_rtc = await cg.get_variable(config[CONF_HARDWARE_RTC_ID])
    cg.add(var.set_hardware_rtc(hardware_rtc))
    status_light = await cg.get_variable(config[CONF_STATUS_LIGHT_ID])
    cg.add(var.set_status_light(status_light))
    wifi_component = await cg.get_variable(config[CONF_WIFI_ID])
    cg.add(var.set_wifi(wifi_component))
    cg.add(var.set_admin_password(config[CONF_ADMIN_PASSWORD]))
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
