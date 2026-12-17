package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"course-registration-system/internal/config"
	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/modules/iam"
	"course-registration-system/internal/modules/registration"
	"course-registration-system/internal/modules/scheduling"
	"course-registration-system/internal/server"

	"github.com/gin-gonic/gin"
)

func main() {
	if err := run(); err != nil {
		slog.Error("API stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	gin.SetMode(cfg.GinMode)

	dbCtx, dbCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer dbCancel()

	appPool, err := database.NewPool(dbCtx, database.PoolConfig{
		URL:      cfg.DatabaseURL,
		MaxConns: cfg.DBMaxConns,
	})
	if err != nil {
		return fmt.Errorf("connect app database: %w", err)
	}
	appStore := database.NewStore(appPool)
	defer appStore.Close()

	authPool, err := database.NewPool(dbCtx, database.PoolConfig{
		URL:      cfg.AuthDatabaseURL,
		MaxConns: cfg.AuthDBMaxConns,
	})
	if err != nil {
		return fmt.Errorf("connect auth database: %w", err)
	}
	authStore := database.NewStore(authPool)
	defer authStore.Close()

	iamRepo := iam.NewRepository(iam.RepositoryDeps{
		AuthDB:      authStore.DB(),
		AuthQuerier: authStore.Queries(),
		AppQuerier:  appStore.Queries(),
	})
	iamSvc := iam.NewService(iamRepo, cfg.MaxPasswordHashes)
	iamHandler := iam.NewHandler(iamSvc)

	schedulingRepo := scheduling.NewRepository(appStore.Queries())
	schedulingSvc := scheduling.NewService(schedulingRepo)
	schedulingHandler := scheduling.NewHandler(schedulingSvc)

	registrationRepo := registration.NewRepository(appStore.Queries(), appStore.DB())
	registrationSvc := registration.NewService(registrationRepo)
	registrationHandler := registration.NewHandler(registrationSvc)

	healthHandler := handler.NewHealthHandler(appStore, authStore)

	router := server.NewRouter(server.RouterDeps{
		Logger:              slog.Default(),
		LoginRateLimitRPS:   cfg.LoginRateLimitRPS,
		LoginRateLimitBurst: cfg.LoginRateLimitBurst,
		Health:              healthHandler,
		IAM:                 iamHandler,
		Scheduling:          schedulingHandler,
		Registration:        registrationHandler,
	})

	srv := &http.Server{
		Addr:              cfg.Address,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- srv.ListenAndServe()
	}()

	slog.Info("Starting API", "address", cfg.Address, "mode", cfg.GinMode)
	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		// A second interrupt can stop the process immediately.
		stop()
	}

	slog.Info("Shutting down API")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}

	if err := <-serverErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	slog.Info("API stopped")
	return nil
}
