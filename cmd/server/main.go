// Command server — точка входа приложения ProxyPath:
// HTTP reverse proxy с веб-панелью управления маршрутами.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"proxypath/internal/auth"
	"proxypath/internal/config"
	"proxypath/internal/handlers"
	"proxypath/internal/proxy"
	"proxypath/internal/repository"
	"proxypath/internal/service"
	"proxypath/internal/session"
	"proxypath/internal/templates"
	"proxypath/migrations"
	"proxypath/web"
)

// version подставляется при сборке через -ldflags "-X main.version=..."
var version = "dev"

func main() {
	migrateOnly := flag.Bool("migrate", false, "применить миграции и выйти")
	showVersion := flag.Bool("version", false, "показать версию и выйти")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	if err := run(*migrateOnly); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run(migrateOnly bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg)
	slog.SetDefault(logger)

	// --- Хранилище ---

	db, err := repository.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	migrateCtx, cancelMigrate := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelMigrate()
	if err := repository.Migrate(migrateCtx, db, migrations.FS); err != nil {
		return err
	}
	logger.Info("database ready", slog.String("path", cfg.DatabasePath))

	if migrateOnly {
		logger.Info("migrations applied, exiting")
		return nil
	}

	// --- Reverse proxy ---

	proxyOpts := proxy.Options{
		XForwarded:    cfg.ProxyXForwarded,
		DialTimeout:   cfg.ProxyDialTimeout,
		IdleConnTTL:   cfg.ProxyIdleConnTTL,
		MaxIdleConns:  cfg.ProxyMaxIdleConns,
		TLSSkipVerify: cfg.ProxyTLSSkipVerify,
	}
	// Один общий транспорт (пул keep-alive соединений) на все маршруты.
	registry := proxy.NewRegistry(proxy.NewTransport(proxyOpts), logger, proxyOpts)

	// --- Слои приложения ---

	repo := repository.NewRouteRepository(db)
	routeService := service.NewRouteService(repo, registry, logger)

	// Первичная загрузка маршрутов в память.
	loadCtx, cancelLoad := context.WithTimeout(context.Background(), 10*time.Second)
	routeService.Reload(loadCtx)
	cancelLoad()

	tpl, err := templates.New(web.Templates())
	if err != nil {
		return err
	}

	sessions := session.NewManager(cfg.SessionSecret, cfg.SessionTTL, session.SecureMode(cfg.CookieSecure))
	authenticator := auth.NewAuthenticator(cfg.AdminLogin, cfg.AdminPassword)
	limiter := auth.NewRateLimiter(10, 5*time.Minute)

	adminHandler := handlers.NewAdminHandler(routeService, tpl, sessions, authenticator, limiter, logger)

	router := handlers.NewRouter(handlers.RouterDeps{
		Admin:    adminHandler,
		Proxy:    registry,
		Sessions: sessions,
		Static:   web.Static(),
		Logger:   logger,
	})

	// --- HTTP сервер ---

	srv := &http.Server{
		Addr:    cfg.Addr(),
		Handler: router,
		// ReadTimeout/WriteTimeout намеренно не выставлены: через прокси
		// могут идти долгие загрузки, скачивания и стриминг. От «медленных»
		// клиентов защищает ReadHeaderTimeout.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// Graceful shutdown по SIGINT/SIGTERM (важно для systemd и Docker).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("server started",
			slog.String("version", version),
			slog.String("addr", srv.Addr),
			slog.Int("routes", registry.Len()),
			slog.String("admin", "/admin"),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Соединения не успели закрыться за отведённое время.
		logger.Error("graceful shutdown failed", slog.String("error", err.Error()))
		_ = srv.Close()
		return err
	}

	logger.Info("server stopped")
	return nil
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}

	var handler slog.Handler
	if cfg.LogFormat == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}
