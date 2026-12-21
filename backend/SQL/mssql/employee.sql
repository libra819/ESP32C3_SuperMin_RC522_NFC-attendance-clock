-- --------------------------------------------------------
-- 主機:                           192.168.11.66
-- 伺服器版本:                        Microsoft SQL Server 2022 (RTM-CU24-GDR) (KB5083252) - 16.0.4250.1
-- 伺服器作業系統:                      Linux (Ubuntu 22.04.5 LTS) <X64>
-- HeidiSQL 版本:                  12.22.0.7382
-- --------------------------------------------------------

/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!40101 SET NAMES  */;
/*!40103 SET @OLD_TIME_ZONE=@@TIME_ZONE */;
/*!40103 SET TIME_ZONE='+00:00' */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;
/*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */;
/*!40111 SET @OLD_SQL_NOTES=@@SQL_NOTES, SQL_NOTES=0 */;


-- 傾印 BTMS 的資料庫結構
CREATE DATABASE "BTMS";
USE "BTMS";

-- 傾印  資料表 BTMS.AttendanceRecords 結構
CREATE TABLE IF NOT EXISTS "AttendanceRecords" (
	"RecordId" BIGINT,
	"EmployeeNo" NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"EmployeeName" NVARCHAR(50) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"CardNumber" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"Status" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS, -- in:上班, out:下班, overtime_in:加班上班, overtime_out:加班下班；NULL:舊資料未記錄
	"PunchTime" DATETIME2(7),
	"CreatedAt" DATETIME2(7) DEFAULT N'getdate()',
	"UpdatedAt" DATETIME2(7) DEFAULT NULL,
	PRIMARY KEY ("RecordId"),
	INDEX "IX_AttendanceRecords_EmployeeNo_PunchTime" ("EmployeeNo", "PunchTime"),
	INDEX "IX_AttendanceRecords_CardNumber" ("CardNumber"),
	CONSTRAINT "CK_AttendanceRecords_Status" CHECK ("Status" IN (N'in', N'out', N'overtime_in', N'overtime_out'))
);

-- 取消選取資料匯出。

-- 傾印  資料表 BTMS.Employees 結構
CREATE TABLE IF NOT EXISTS "Employees" (
	"EmployeeId" INT,
	"EmployeeName" NVARCHAR(50) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"EmployeeNo" NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"DepartmentId" INT,
	"HireDate" DATETIME2(7) DEFAULT NULL,
	"Email" NVARCHAR(100) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"PasswordHash" NVARCHAR(200) COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"IsActive" BIT,
	"IsAdmin" BIT DEFAULT N'(0)',
	"Birthday" DATETIME DEFAULT NULL,
	"JobTitle" NVARCHAR(50) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"Phone" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"HouseholdAddress" NVARCHAR(200) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"MailingAddress" NVARCHAR(200) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"EmergencyContact" NVARCHAR(50) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"EmergencyContactPhone" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"HighestEducation" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"HighestEducationSchool" NVARCHAR(100) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"HighestEducationDepartment" NVARCHAR(100) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"GraduationDate" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"UpdatedBy" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"UpdatedAt" DATETIME DEFAULT NULL,
	"IdNumber" NVARCHAR(100) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"Extension" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	"CardNumber" NVARCHAR(20) DEFAULT NULL COLLATE Chinese_Taiwan_Stroke_CI_AS,
	PRIMARY KEY ("EmployeeId"),
	INDEX "IX_Employees_DepartmentId" ("DepartmentId"),
	UNIQUE INDEX "IX_Employees_Email" ("Email"),
	UNIQUE INDEX "IX_Employees_EmployeeNo" ("EmployeeNo"),
	CONSTRAINT "FK_Employees_Departments_DepartmentId" FOREIGN KEY ("DepartmentId") REFERENCES "dbo"."Departments" ("DepartmentId") ON UPDATE NO_ACTION ON DELETE NO_ACTION
);

-- 取消選取資料匯出。

/*!40103 SET TIME_ZONE=IFNULL(@OLD_TIME_ZONE, 'system') */;
/*!40101 SET SQL_MODE=IFNULL(@OLD_SQL_MODE, '') */;
/*!40014 SET FOREIGN_KEY_CHECKS=IFNULL(@OLD_FOREIGN_KEY_CHECKS, 1) */;
/*!40101 SET CHARACTER_SET_CLIENT=@OLD_CHARACTER_SET_CLIENT */;
/*!40111 SET SQL_NOTES=IFNULL(@OLD_SQL_NOTES, 1) */;
