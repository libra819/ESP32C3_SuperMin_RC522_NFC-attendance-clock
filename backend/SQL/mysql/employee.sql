-- --------------------------------------------------------
-- 主機:                           192.168.11.66
-- 伺服器版本:                        10.11.16-MariaDB-ubu2204 - mariadb.org binary distribution
-- 伺服器作業系統:                      debian-linux-gnu
-- HeidiSQL 版本:                  12.22.0.7382
-- --------------------------------------------------------

/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!40101 SET NAMES utf8 */;
/*!50503 SET NAMES utf8mb4 */;
/*!40103 SET @OLD_TIME_ZONE=@@TIME_ZONE */;
/*!40103 SET TIME_ZONE='+00:00' */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;
/*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */;
/*!40111 SET @OLD_SQL_NOTES=@@SQL_NOTES, SQL_NOTES=0 */;


-- 傾印 BTMS 的資料庫結構
DROP DATABASE IF EXISTS `BTMS`;
CREATE DATABASE IF NOT EXISTS `BTMS` /*!40100 DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci */;
USE `BTMS`;

-- 傾印  資料表 BTMS.attendance_records 結構
DROP TABLE IF EXISTS `attendance_records`;
CREATE TABLE IF NOT EXISTS `attendance_records` (
  `record_id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '打卡紀錄流水號 (主鍵)',
  `employee_no` varchar(20) NOT NULL COMMENT '員工編號 (參照 employees.employee_no)',
  `employee_name` varchar(50) NOT NULL COMMENT '員工姓名 (歷史快照)',
  `card_number` varchar(20) DEFAULT NULL COMMENT '刷卡卡號 (歷史快照)',
  `status` varchar(20) DEFAULT NULL COMMENT '打卡狀態 (in:上班, out:下班, overtime_in:加班上班, overtime_out:加班下班；NULL:舊資料未記錄)',
  `punch_time` datetime(6) NOT NULL COMMENT '實際打卡時間',
  `created_at` datetime(6) NOT NULL DEFAULT current_timestamp(6) COMMENT '資料建立時間',
  `updated_at` datetime(6) NOT NULL DEFAULT current_timestamp(6) ON UPDATE current_timestamp(6) COMMENT '最後修改時間',
  PRIMARY KEY (`record_id`),
  KEY `idx_attendance_emp_no_punch_time` (`employee_no`,`punch_time`),
  KEY `idx_attendance_card_number` (`card_number`),
  CONSTRAINT `fk_attendance_employee_no` FOREIGN KEY (`employee_no`) REFERENCES `employees` (`employee_no`) ON UPDATE CASCADE,
  CONSTRAINT `ck_attendance_status` CHECK (`status` IN ('in', 'out', 'overtime_in', 'overtime_out'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='員工打卡紀錄表';

-- 取消選取資料匯出。

-- 傾印  資料表 BTMS.employees 結構
DROP TABLE IF EXISTS `employees`;
CREATE TABLE IF NOT EXISTS `employees` (
  `employee_id` int(11) NOT NULL AUTO_INCREMENT COMMENT '員工流水號 (主鍵)',
  `employee_no` varchar(20) NOT NULL COMMENT '員工編號 (唯一)',
  `employee_name` varchar(50) NOT NULL COMMENT '員工姓名',
  `card_number` varchar(20) DEFAULT NULL COMMENT '刷卡卡號 (允許 NULL，但有值時唯一)',
  `department_id` int(11) NOT NULL COMMENT '部門 ID',
  `hire_date` datetime(6) DEFAULT NULL COMMENT '到職日期',
  `email` varchar(100) NOT NULL COMMENT '電子信箱',
  `password_hash` varchar(200) NOT NULL COMMENT '密碼雜湊值',
  `is_active` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否啟用/在職 (1:是, 0:否)',
  `is_admin` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否為管理員 (1:是, 0:否)',
  `birthday` date DEFAULT NULL COMMENT '生日',
  `job_title` varchar(50) DEFAULT NULL COMMENT '職稱',
  `phone` varchar(20) DEFAULT NULL COMMENT '聯絡電話',
  `household_address` varchar(200) DEFAULT NULL COMMENT '戶籍地址',
  `mailing_address` varchar(200) DEFAULT NULL COMMENT '通訊地址',
  `emergency_contact` varchar(50) DEFAULT NULL COMMENT '緊急聯絡人',
  `emergency_contact_phone` varchar(20) DEFAULT NULL COMMENT '緊急聯絡人電話',
  `highest_education` varchar(20) DEFAULT NULL COMMENT '最高學歷',
  `highest_education_school` varchar(100) DEFAULT NULL COMMENT '畢業學校',
  `highest_education_department` varchar(100) DEFAULT NULL COMMENT '畢業科系',
  `graduation_date` varchar(20) DEFAULT NULL COMMENT '畢業年月',
  `id_number` varchar(100) DEFAULT NULL COMMENT '身分證字號 (建議加密儲存)',
  `extension` varchar(20) DEFAULT NULL COMMENT '分機號碼',
  `updated_by` varchar(20) DEFAULT NULL COMMENT '最後修改者',
  `created_at` datetime(6) NOT NULL DEFAULT current_timestamp(6) COMMENT '資料建立時間',
  `updated_at` datetime(6) NOT NULL DEFAULT current_timestamp(6) ON UPDATE current_timestamp(6) COMMENT '最後修改時間',
  PRIMARY KEY (`employee_id`),
  UNIQUE KEY `uk_employees_employee_no` (`employee_no`),
  UNIQUE KEY `uk_employees_email` (`email`),
  UNIQUE KEY `uk_employees_card_number` (`card_number`),
  KEY `idx_employees_department_id` (`department_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='員工主檔';

-- 取消選取資料匯出。

/*!40103 SET TIME_ZONE=IFNULL(@OLD_TIME_ZONE, 'system') */;
/*!40101 SET SQL_MODE=IFNULL(@OLD_SQL_MODE, '') */;
/*!40014 SET FOREIGN_KEY_CHECKS=IFNULL(@OLD_FOREIGN_KEY_CHECKS, 1) */;
/*!40101 SET CHARACTER_SET_CLIENT=@OLD_CHARACTER_SET_CLIENT */;
/*!40111 SET SQL_NOTES=IFNULL(@OLD_SQL_NOTES, 1) */;
