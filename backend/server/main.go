// 打卡鐘後端：登記員工卡號、管理打卡紀錄，支援 MySQL/MariaDB 與 SQL Server。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // Windows 與精簡容器可能沒有時區資料
)

func main() {
	if err := run(); err != nil {
		slog.Error("伺服器結束", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := loadDotEnv(".env"); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, err := openDB(startup, cfg.Connection.Dialect, cfg.Connection.DSN)
	if err != nil {
		return err
	}
	defer db.Close()

	st := &store{db: db, d: cfg.Connection.Dialect, loc: cfg.Location, name: cfg.Connection.Name, duplicateWindow: cfg.DuplicateWindow}
	info, err := st.connectionInfo(startup)
	if err != nil {
		return err
	}
	slog.Info("資料庫已連線", "connection_name", cfg.Connection.Name, "driver", info.Driver, "database", info.Database, "version", info.Version)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           newHandler(st, cfg.APIKey, cfg.BasePath),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("伺服器已啟動", "addr", cfg.ListenAddr, "base_path", cfg.BasePath+"/", "timezone", cfg.Location.String(), "duplicate_window", cfg.DuplicateWindow.String())

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	slog.Info("伺服器已停止")
	return nil
}
