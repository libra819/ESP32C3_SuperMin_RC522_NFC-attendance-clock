-- 測試用結構：依 backend/SQL/mssql/employee.sql 的欄位整理成可在 SQL Server 執行的語法。
-- HeidiSQL 匯出檔遺漏 IDENTITY / NOT NULL，且語法無法直接在 SQL Server 執行。
CREATE TABLE [Employees] (
	[EmployeeId] INT IDENTITY(1,1) NOT NULL PRIMARY KEY,
	[EmployeeName] NVARCHAR(50) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[EmployeeNo] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[DepartmentId] INT NOT NULL,
	[Email] NVARCHAR(100) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[PasswordHash] NVARCHAR(200) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[IsActive] BIT NOT NULL,
	[IsAdmin] BIT NOT NULL DEFAULT (0),
	[UpdatedBy] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NULL,
	[UpdatedAt] DATETIME NULL,
	[CardNumber] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NULL,
	INDEX [IX_Employees_DepartmentId] ([DepartmentId]),
	INDEX [IX_Employees_Email] UNIQUE ([Email]),
	INDEX [IX_Employees_EmployeeNo] UNIQUE ([EmployeeNo])
);
CREATE TABLE [AttendanceRecords] (
	[RecordId] BIGINT IDENTITY(1,1) NOT NULL PRIMARY KEY,
	[EmployeeNo] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[EmployeeName] NVARCHAR(50) COLLATE Chinese_Taiwan_Stroke_CI_AS NOT NULL,
	[CardNumber] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NULL,
	[Status] NVARCHAR(20) COLLATE Chinese_Taiwan_Stroke_CI_AS NULL CONSTRAINT [CK_AttendanceRecords_Status] CHECK ([Status] IN (N'in', N'out', N'overtime_in', N'overtime_out')),
	[PunchTime] DATETIME2(7) NOT NULL,
	[CreatedAt] DATETIME2(7) NOT NULL DEFAULT (getdate()),
	[UpdatedAt] DATETIME2(7) NULL,
	INDEX [IX_AttendanceRecords_EmployeeNo_PunchTime] ([EmployeeNo], [PunchTime]),
	INDEX [IX_AttendanceRecords_CardNumber] ([CardNumber])
);
