package server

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

	"course-registration-system/internal/admin"
	"course-registration-system/internal/config"
	"course-registration-system/internal/dao"
	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/router"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
)

const (
	dbConnectTimeout      = 10 * time.Second
	shutdownGraceTimeout  = 10 * time.Second
	httpReadHeaderTimeout = 5 * time.Second
	httpReadTimeout       = 10 * time.Second
	httpWriteTimeout      = 25 * time.Second
	httpIdleTimeout       = 60 * time.Second
)

// Options configures server handler and middleware wiring over existing database stores.
type Options struct {
	Logger                   *slog.Logger
	MaxPasswordHashes        int
	LoginRateLimitRPS        float64
	LoginRateLimitBurst      int
	RegistrationWriteTimeout time.Duration
	TrustedProxyCIDRs        []string
}

// NewHandler wires the DAO, service, admin, handler, and HTTP router layers onto dual database stores.
func NewHandler(appStore, authStore *database.Store, opts Options) *gin.Engine {
	iamDAO := dao.NewIAMDAO(dao.IAMDeps{
		AuthDB:      authStore.DB(),
		AuthQuerier: authStore.Queries(),
		AppQuerier:  appStore.Queries(),
		AppDB:       appStore.DB(),
	})
	iamSvc := service.NewIAMService(iamDAO, opts.MaxPasswordHashes)
	adminSvc := admin.NewService(iamDAO, service.PasswordHash)

	schedulingDAO := dao.NewSchedulingDAO(appStore.Queries(), appStore.DB())
	schedulingSvc := service.NewSchedulingService(schedulingDAO)

	registrationDAO := dao.NewRegistrationDAO(appStore.Queries(), appStore.DB())
	registrationSvc := service.NewRegistrationService(registrationDAO)

	return router.New(router.Deps{
		Logger:              opts.Logger,
		LoginRateLimitRPS:   opts.LoginRateLimitRPS,
		LoginRateLimitBurst: opts.LoginRateLimitBurst,
		TrustedProxyCIDRs:   opts.TrustedProxyCIDRs,
		Health:              handler.NewHealthHandler(appStore, authStore),
		IAM:                 handler.NewIAMHandler(iamSvc),
		Admin:               admin.NewHandler(adminSvc),
		Scheduling:          handler.NewSchedulingHandler(schedulingSvc),
		Registration:        handler.NewRegistrationHandlerWithTimeout(registrationSvc, opts.RegistrationWriteTimeout),
	})
}

// Run loads configuration, initializes dual PostgreSQL pools, serves HTTP, and shuts down gracefully on SIGINT/SIGTERM.
func Run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	gin.SetMode(cfg.GinMode)

	dbCtx, dbCancel := context.WithTimeout(context.Background(), dbConnectTimeout)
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

	engine := NewHandler(appStore, authStore, Options{
		Logger:                   slog.Default(),
		MaxPasswordHashes:        cfg.MaxPasswordHashes,
		LoginRateLimitRPS:        cfg.LoginRateLimitRPS,
		LoginRateLimitBurst:      cfg.LoginRateLimitBurst,
		RegistrationWriteTimeout: cfg.RegistrationWriteTimeout,
		TrustedProxyCIDRs:        cfg.TrustedProxyCIDRs,
	})

	writeTimeout := cfg.HTTPWriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = httpWriteTimeout
	}
	srv := &http.Server{
		Addr:              cfg.Address,
		Handler:           engine,
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       httpIdleTimeout,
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
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGraceTimeout)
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
