-- 既有的 BTMS 資料庫升級用：新增打卡狀態欄位，保留原有資料。只需執行一次。
-- 原有紀錄的 status 會是 NULL，因為無法得知當時的狀態。
USE `BTMS`;

ALTER TABLE `attendance_records`
  ADD COLUMN `status` varchar(20) DEFAULT NULL COMMENT '打卡狀態 (in:上班, out:下班, overtime_in:加班上班, overtime_out:加班下班；NULL:舊資料未記錄)' AFTER `card_number`;

ALTER TABLE `attendance_records`
  ADD CONSTRAINT `ck_attendance_status` CHECK (`status` IN ('in', 'out', 'overtime_in', 'overtime_out'));
