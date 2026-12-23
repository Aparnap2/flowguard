// Package web wires the HTTP router, handlers and templates. It depends on auth
// and storage through narrow interfaces provided at construction.
package web

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/contract"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/events"
	"github.com/Aparnap2/flowguard/internal/n8n"
	"github.com/Aparnap2/flowguard/internal/observability"
	"github.com/Aparnap2/flowguard/internal/recovery"
	webassets "github.com/Aparnap2/flowguard/web"
)

// Store is the persistence surface the web layer needs.
type Store interface {
	Ping(ctx context.Context) error
	PoolStats() observability.PoolStats
}

// N8NService is the n8n integration surface the web layer needs. It is
// satisfied by *n8n.Service.
type N8NService interface {
	Register(ctx context.Context, actor n8n.Actor, name, baseURL, apiKey string) (domain.N8NInstance, error)
	List(ctx context.Context) ([]domain.N8NInstance, error)
	Get(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error)
	TestConnection(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error)
	Sync(ctx context.Context, id uuid.UUID) (n8n.SyncResult, error)
	Delete(ctx context.Context, actor n8n.Actor, id uuid.UUID) error
	View(ctx context.Context, id uuid.UUID) (n8n.View, error)
}

// ContractService is the Test Lab surface the web layer needs. It is satisfied
// by *contract.Service.
type ContractService interface {
	List(ctx context.Context) ([]contract.ListItem, error)
	Get(ctx context.Context, id uuid.UUID) (contract.Detail, error)
	Create(ctx context.Context, actor contract.Actor, in contract.CreateInput) (domain.Contract, domain.ContractVersion, error)
	Update(ctx context.Context, actor contract.Actor, in contract.UpdateInput) (domain.Contract, domain.ContractVersion, error)
	Delete(ctx context.Context, actor contract.Actor, id uuid.UUID) error
	Run(ctx context.Context, actor contract.Actor, contractID uuid.UUID, inputJSON, outputJSON string) (domain.ContractRun, error)
	GetRun(ctx context.Context, contractID, runID uuid.UUID) (domain.ContractRun, error)
}

// OperationService is the read-only operation detail surface the Recovery
// Center needs. It is satisfied by *operation.Service.
type OperationService interface {
	Get(ctx context.Context, id uuid.UUID) (domain.OperationDetail, error)
	List(ctx context.Context, state domain.OperationState, limit int) ([]domain.BusinessOperation, error)
}

// RecoveryService is the M6 recovery engine surface the web layer needs. It is
// satisfied by *recovery.Service. The web layer never writes recovery tables
// directly and never bypasses planning, approval, or execution guards.
type RecoveryService interface {
	DryRun(ctx context.Context, operationID uuid.UUID) (recovery.PlanDecision, error)
	Plan(ctx context.Context, operationID uuid.UUID, actor recovery.Actor) (domain.RecoveryPlan, error)
	Approve(ctx context.Context, planID uuid.UUID, expectedVersion int, actor recovery.Actor) (domain.RecoveryPlan, error)
	Execute(ctx context.Context, planID uuid.UUID, in recovery.ExecuteInput) (domain.RecoveryAttempt, error)
	GetPlan(ctx context.Context, planID uuid.UUID) (domain.RecoveryPlan, error)
	GetDetail(ctx context.Context, operationID uuid.UUID) (domain.RecoveryDetail, error)
	ListPlans(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryPlan, error)
	ListAttempts(ctx context.Context, operationID uuid.UUID) ([]domain.RecoveryAttempt, error)
}

// ReconciliationService is the bounded read-only reconciliation surface. It is
// satisfied by *reconciliation.Service.
type ReconciliationService interface {
	Reconcile(ctx context.Context, operationID uuid.UUID, actor recovery.Actor) (domain.ReconciliationAttempt, error)
}

// RecoveryQueue is the bounded queue read model. It is satisfied by *storage.Store.
type RecoveryQueue interface {
	ListRecoveryQueue(ctx context.Context, state domain.OperationState, limit int) ([]domain.RecoveryQueueItem, error)
}

// EventService is the durable Event Inbox surface. It is satisfied by *events.Service.
type EventService interface {
	Stats(ctx context.Context) (domain.EventStats, error)
	List(ctx context.Context, status domain.EventStatus, limit int) ([]domain.InboundEvent, error)
	Reprocess(ctx context.Context, actor events.Actor, id uuid.UUID) (domain.InboundEvent, error)
}

// VerificationService is the read-only external-effects surface. It is satisfied by *verification.Service.
type VerificationService interface {
	ListByOperation(ctx context.Context, opID uuid.UUID) ([]domain.ExternalEffect, error)
}

// ConsistencyService is the read-only M9 consistency surface. It is satisfied by *consistency.Service.
type ConsistencyService interface {
	ListRuns(ctx context.Context, opID uuid.UUID, limit int) ([]domain.ConsistencyRun, error)
	ListOpenDiscrepancies(ctx context.Context, limit int) ([]domain.Discrepancy, error)
}

// ProcessGraphStore derives the real process map from persisted transitions.
// It is satisfied by *storage.Store.
type ProcessGraphStore interface {
	GetProcessGraph(ctx context.Context, operationType string) (domain.ProcessGraph, error)
}

// CompensationViewStore is the bounded read-only M10 compensation view surface.
// It is satisfied by *storage.Store.
type CompensationViewStore interface {
	ListCompensationContracts(ctx context.Context, limit int) ([]domain.CompensationContract, error)
	ListRecentCompensationPlans(ctx context.Context, limit int) ([]domain.CompensationPlan, error)
}

// DriftViewService is the bounded M11 drift detection surface.
// It is satisfied by *drift.Service.
type DriftViewService interface {
	ListOpen(ctx context.Context, limit int) ([]domain.DriftFinding, error)
	Scan(ctx context.Context) (domain.DriftScanSummary, []domain.DriftFinding, error)
}

// Deps are the server's collaborators.
type Deps struct {
	Config         config.Config
	Logger         *slog.Logger
	Auth           *auth.Service
	Store          Store
	Metrics        *observability.Registry
	N8N            N8NService
	Contracts      ContractService
	Operations     OperationService
	Recovery       RecoveryService
	Reconciliation ReconciliationService
	RecoveryQueue  RecoveryQueue
	Events         EventService
	Verification   VerificationService
	Consistency    ConsistencyService
	Process        ProcessGraphStore
	Compensations  CompensationViewStore
	Drift          DriftViewService
	Version        string
	Commit         string
}

// Server holds HTTP dependencies.
type Server struct {
	cfg            config.Config
	log            *slog.Logger
	auth           *auth.Service
	store          Store
	metrics        *observability.Registry
	n8n            N8NService
	contracts      ContractService
	operations     OperationService
	recovery       RecoveryService
	reconciliation ReconciliationService
	queue          RecoveryQueue
	events         EventService
	verification   VerificationService
	consistency    ConsistencyService
	process        ProcessGraphStore
	compensations  CompensationViewStore
	drift          DriftViewService
	version        string
	commit         string
	started        time.Time
}

// NewServer builds the server and parses templates.
func NewServer(d Deps) (*Server, error) {
	if d.Auth == nil || d.Store == nil || d.Metrics == nil || d.Logger == nil {
		return nil, errors.New("web: server dependencies are required")
	}
	return &Server{
		cfg:            d.Config,
		log:            d.Logger,
		auth:           d.Auth,
		store:          d.Store,
		metrics:        d.Metrics,
		n8n:            d.N8N,
		contracts:      d.Contracts,
		operations:     d.Operations,
		recovery:       d.Recovery,
		reconciliation: d.Reconciliation,
		queue:          d.RecoveryQueue,
		events:         d.Events,
		verification:   d.Verification,
		consistency:    d.Consistency,
		process:        d.Process,
		compensations:  d.Compensations,
		drift:          d.Drift,
		version:        d.Version,
		commit:         d.Commit,
		started:        time.Now(),
	}, nil
}

// Handler returns the fully wired HTTP handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(
		observability.RequestIDMiddleware,
		observability.LoggerMiddleware(s.log),
		observability.Recoverer(s.log),
		observability.SecurityHeaders,
		observability.MaxBodyMiddleware(s.cfg.HTTP.MaxBodyBytes),
		observability.MetricsMiddleware(s.metrics),
	)

	staticFS, err := fs.Sub(webassets.FS, "static")
	if err != nil {
		// The embed directive guarantees this sub-tree exists; a failure here is
		// a programming error and must not be silently ignored.
		panic("web: static assets missing from embedded FS: " + err.Error())
	}
	r.Handle("/static/*", cacheControl(http.StripPrefix("/static/", http.FileServer(http.FS(staticFS)))))

	r.Get("/healthz", s.healthz)
	r.Get("/readyz", s.readyz)
	r.Get("/metrics", s.metricsHandler)
	r.Get("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	r.Group(func(r chi.Router) {
		r.Use(s.auth.LoadSession)
		r.Use(s.auth.CSRFMiddleware)

		r.Get("/login", s.loginPage)
		r.Post("/login", s.loginSubmit)
		r.Post("/logout", s.logout)

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAuth)

			r.Get("/", s.dashboard)
			r.Get("/partials/status", s.statusPartial)
			r.Get("/settings", s.settings)

			r.Get("/instances", s.instancesPage)
			r.Get("/instances/{id}", s.instanceDetail)

			r.Get("/contracts", s.contractsPage)
			r.Get("/contracts/{id}", s.contractDetail)
			r.Get("/contracts/{id}/runs/{runID}", s.contractRunDetail)

			r.Get("/events", s.eventsPage)
			r.Get("/process", s.processExplorerPage)
			r.Get("/operations", s.operationsPage)
			r.Get("/operations/{id}", s.operationDetailPage)
			r.Get("/consistency", s.consistencyPage)
			r.Get("/drift", s.driftPage)

			r.Get("/recovery", s.recoveryQueuePage)
			r.Get("/recovery/{operationID}", s.recoveryDetailPage)
			r.Get("/compensations", s.compensationsPage)

			r.Group(func(r chi.Router) {
				r.Use(auth.RequireRole(domain.RoleOwner, domain.RoleAdmin, domain.RoleMember))
				r.Post("/contracts", s.createContract)
				r.Post("/contracts/{id}/update", s.updateContract)
				r.Post("/contracts/{id}/delete", s.deleteContract)
				r.Post("/contracts/{id}/run", s.runContract)
			})

			// Dry-run planning is read-only and available to every
			// authenticated role; it persists no plan or audit event.
			r.Post("/recovery/{operationID}/dry-run", s.recoveryDryRun)

			r.Group(func(r chi.Router) {
				r.Use(auth.RequireRole(domain.RoleOwner, domain.RoleAdmin))
				r.Post("/instances", s.createInstance)
				r.Post("/instances/{id}/test", s.testInstance)
				r.Post("/instances/{id}/sync", s.syncInstance)
				r.Post("/instances/{id}/delete", s.deleteInstance)
				r.Post("/drift/scan", s.runDriftScan)

				r.Get("/users", s.usersPage)
				r.Post("/users", s.createUser)
				r.Post("/users/{id}/active", s.setUserActive)

				r.Post("/recovery/{operationID}/plans", s.recoveryCreatePlan)
				r.Post("/recovery/{operationID}/plans/{planID}/approve", s.recoveryApprovePlan)
				r.Post("/recovery/{operationID}/plans/{planID}/execute", s.recoveryExecutePlan)
				r.Post("/recovery/{operationID}/reconcile", s.recoveryReconcile)

				r.Post("/events/{id}/reprocess", s.reprocessEvent)
			})
		})
	})

	r.NotFound(s.notFound)
	r.MethodNotAllowed(s.methodNotAllowed)
	return r
}

func cacheControl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		next.ServeHTTP(w, r)
	})
}
