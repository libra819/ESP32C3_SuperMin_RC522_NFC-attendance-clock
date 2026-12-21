-- 既有的 BTMS 資料庫升級用：新增打卡狀態欄位，保留原有資料。只需執行一次。
-- in:上班, out:下班, overtime_in:加班上班, overtime_out:加班下班
-- 原有紀錄的 Status 會是 NULL，因為無法得知當時的狀態。
USE [BTMS];

ALTER TABLE [dbo].[AttendanceRecords]
	ADD [Status] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NULL
	CONSTRAINT [CK_AttendanceRecords_Status] CHECK ([Status] IN (N'in', N'out', N'overtime_in', N'overtime_out'));
