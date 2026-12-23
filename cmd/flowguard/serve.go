package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/consistency"
	"github.com/Aparnap2/flowguard/internal/contract"
	"github.com/Aparnap2/flowguard/internal/drift"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/jobs"
	"github.com/Aparnap2/flowguard/internal/n8n"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/operation"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
	"github.com/Aparnap2/flowguard/internal/recovery"
	"github.com/Aparnap2/flowguard/internal/secret"
	"github.com/Aparnap2/flowguard/internal/storage"
	"github.com/Aparnap2/flowguard/internal/verification"
	"github.com/Aparnap2/flowguard/internal/web"
)

func runServe(_ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := observability.NewLogger(os.Stdout, cfg.Log.Level, cfg.Log.Format)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := storage.New(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer store.Close()

	if cfg.AutoMigrate {
		if err := store.Migrate(ctx); err != nil {
			return err
		}
	} else if err := store.CheckSchemaVersion(ctx); err != nil {
		return err
	}

	authService := auth.NewService(store, cfg.Auth.SessionSecret, auth.SessionConfig{
		SessionTTL:         cfg.Auth.SessionTTL,
		SessionIdleTimeout: cfg.Auth.SessionIdleTimeout,
		LoginRateLimit:     cfg.Auth.LoginRateLimit,
		LoginRateWindow:    cfg.Auth.LoginRateWindow,
		SecureCookies:      cfg.Auth.SecureCookies,
	})

	created, err := authService.EnsureBootstrap(ctx, cfg.Bootstrap.AdminEmail, cfg.Bootstrap.AdminPassword)
	if err != nil {
		return fmt.Errorf("bootstrap owner: %w", err)
	}
	if created {
		logger.Info("bootstrap owner created", "email", cfg.Bootstrap.AdminEmail)
	}

	metrics := observability.NewRegistry(version, commit)

	var credentialBox *secret.Box
	if len(cfg.Auth.EncryptionKey) > 0 {
		credentialBox, err = secret.New(cfg.Auth.EncryptionKey)
		if err != nil {
			return err
		}
	} else {
		logger.Warn("FLOWGUARD_ENCRYPTION_KEY is not set; n8n instance registration is unavailable")
	}
	n8nService, err := n8n.NewService(store, credentialBox, logger)
	if err != nil {
		return err
	}
	contractService, err := contract.NewService(store, logger)
	if err != nil {
		return err
	}
	operationService, err := operation.NewService(store, logger)
	if err != nil {
		return err
	}
	eventService, err := events.NewService(store, logger, events.Config{})
	if err != nil {
		return err
	}
	verificationService, err := verification.NewService(store, logger, verification.DefaultVerifyTimeout)
	if err != nil {
		return err
	}
	consistencyService, err := consistency.NewService(store, logger, consistency.Config{})
	if err != nil {
		return err
	}
	driftService, err := drift.NewService(store, logger, drift.Config{})
	if err != nil {
		return err
	}

	// Recovery planning is deterministic and separate from execution. No replay
	// executors are registered by default, so replay actions fail closed until a
	// future milestone registers an authorized implementation.
	recoveryRegistry := recovery.NewRegistry()
	reconcileRegistry := reconciliation.NewRegistry()
	if err := reconcileRegistry.Register(reconciliation.NewEvidenceStrategy()); err != nil {
		return err
	}
	reconcileService, err := reconciliation.NewService(store, reconcileRegistry, reconciliation.DefaultConfig(), logger,
		reconciliation.WithTransitioner(operationService),
	)
	if err != nil {
		return err
	}
	recoveryService, err := recovery.NewService(store, recovery.DefaultPolicy(), logger,
		recovery.WithContractResolver(recovery.NewStoreContractResolver(store)),
		recovery.WithRegistry(recoveryRegistry),
		recovery.WithReconciler(reconcileService),
	)
	if err != nil {
		return err
	}

	jobClient, err := jobs.NewWithReconciler(ctx, store.Pool(), n8nService, reconcileService, logger, jobs.Config{RunOnStart: true})
	if err != nil {
		return err
	}
	if err := jobClient.Start(ctx); err != nil {
		return err
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := jobClient.Stop(stopCtx); err != nil {
			logger.Warn("stop background jobs", "error", err)
		}
	}()

	server, err := web.NewServer(web.Deps{
		Config:         cfg,
		Logger:         logger,
		Auth:           authService,
		Store:          store,
		Metrics:        metrics,
		N8N:            n8nService,
		Contracts:      contractService,
		Operations:     operationService,
		Recovery:       recoveryService,
		Reconciliation: reconcileService,
		RecoveryQueue:  store,
		Events:         eventService,
		Verification:   verificationService,
		Consistency:    consistencyService,
		Process:        store,
		Compensations:  store,
		Drift:          driftService,
		Version:        version,
		Commit:         commit,
	})
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           server.Handler(),
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		MaxHeaderBytes:    1 << 20,
	}

	go cleanupSessions(ctx, store, logger)

	if cfg.SessionSecretGenerated {
		logger.Warn("using an ephemeral development session secret; sessions will not survive restart")
	}
	logger.Info("flowguard starting",
		"addr", cfg.HTTP.Addr,
		"env", cfg.Env,
		"version", version,
		"commit", commit,
		"base_url", cfg.BaseURL,
	)

	serveErr := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutdown requested; draining", "timeout", cfg.HTTP.ShutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	logger.Info("shutdown complete")
	return nil
}

// cleanupSessions removes expired sessions once per hour until shutdown.
func cleanupSessions(ctx context.Context, store *storage.Store, logger interface {
	Info(string, ...any)
	Warn(string, ...any)
}) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			n, err := store.DeleteExpiredSessions(cleanupCtx)
			cancel()
			if err != nil {
				logger.Warn("session cleanup failed", "error", err)
				continue
			}
			if n > 0 {
				logger.Info("expired sessions removed", "count", n)
			}
		}
	}
}
