// Package jobs runs FlowGuard's durable background work with River, backed by
// the same PostgreSQL database. Jobs are idempotent: a retried or redelivered
// job may run twice, so every worker must be safe to repeat.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/n8n"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
)

// Defaults for the background scheduler.
const (
	DefaultSyncInterval      = time.Minute
	DefaultReconcileInterval = 2 * time.Minute
	DefaultReconcileBatch    = 25
	jobTimeout               = 3 * time.Minute
	maxWorkers               = 5
)

// SyncInstanceArgs asks for one n8n discovery sync.
type SyncInstanceArgs struct {
	InstanceID uuid.UUID `json:"instance_id"`
}

// Kind implements river.JobArgs.
func (SyncInstanceArgs) Kind() string { return "n8n.sync_instance" }

// InsertOpts bounds retries for a single instance sync.
func (SyncInstanceArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// SyncAllArgs asks for a sync of every configured instance.
type SyncAllArgs struct{}

// Kind implements river.JobArgs.
func (SyncAllArgs) Kind() string { return "n8n.sync_all" }

// InsertOpts bounds retries for the fan-out job.
//
// Deliberately no UniqueOpts: River's default unique states include
// "completed", so a unique periodic job would block every later periodic run
// once the first one completes. Duplicate fan-out runs are harmless because
// each instance sync is an idempotent upsert.
func (SyncAllArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// Syncer is the n8n service surface workers need.
type Syncer interface {
	Sync(ctx context.Context, id uuid.UUID) (n8n.SyncResult, error)
	List(ctx context.Context) ([]domain.N8NInstance, error)
}

type syncWorker struct {
	river.WorkerDefaults[SyncInstanceArgs]
	syncer Syncer
	log    *slog.Logger
}

func (w *syncWorker) Timeout(*river.Job[SyncInstanceArgs]) time.Duration { return jobTimeout }

func (w *syncWorker) Work(ctx context.Context, job *river.Job[SyncInstanceArgs]) error {
	res, err := w.syncer.Sync(ctx, job.Args.InstanceID)
	if err != nil {
		w.log.WarnContext(ctx, "background n8n sync failed", "instance_id", job.Args.InstanceID, "attempt", job.Attempt, "error", err)
		return fmt.Errorf("sync n8n instance %s: %w", job.Args.InstanceID, err)
	}
	w.log.InfoContext(ctx, "background n8n sync complete", "instance_id", job.Args.InstanceID,
		"workflows", res.Workflows, "executions", res.Executions)
	return nil
}

type syncAllWorker struct {
	river.WorkerDefaults[SyncAllArgs]
	syncer Syncer
	log    *slog.Logger
}

func (w *syncAllWorker) Timeout(*river.Job[SyncAllArgs]) time.Duration { return jobTimeout }

// Work syncs every instance and reports a joined error if any failed. The job
// is safe to retry because all writes are idempotent upserts.
func (w *syncAllWorker) Work(ctx context.Context, _ *river.Job[SyncAllArgs]) error {
	instances, err := w.syncer.List(ctx)
	if err != nil {
		return fmt.Errorf("list n8n instances: %w", err)
	}
	var errs []error
	for _, inst := range instances {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := w.syncer.Sync(ctx, inst.ID); err != nil {
			w.log.WarnContext(ctx, "background n8n sync failed", "instance_id", inst.ID, "error", err)
			errs = append(errs, fmt.Errorf("instance %s: %w", inst.ID, err))
		}
	}
	return errors.Join(errs...)
}

// ReconcileScanner performs one bounded read-only reconciliation scan.
type ReconcileScanner interface {
	Scan(ctx context.Context, maxBatch int) (reconciliation.ScanResult, error)
}

// ReconcileScanArgs asks for one bounded reconciliation scan.
type ReconcileScanArgs struct {
	MaxBatch int `json:"max_batch"`
}

// Kind implements river.JobArgs.
func (ReconcileScanArgs) Kind() string { return "reconciliation.scan" }

// InsertOpts bounds retries. Like the sync fan-out job this is deliberately
// non-unique so periodic scans keep running; each scan is lease-guarded and
// idempotent at the attempt level.
func (ReconcileScanArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

type reconcileScanWorker struct {
	river.WorkerDefaults[ReconcileScanArgs]
	scanner ReconcileScanner
	log     *slog.Logger
}

func (w *reconcileScanWorker) Timeout(*river.Job[ReconcileScanArgs]) time.Duration { return jobTimeout }

func (w *reconcileScanWorker) Work(ctx context.Context, job *river.Job[ReconcileScanArgs]) error {
	res, err := w.scanner.Scan(ctx, job.Args.MaxBatch)
	if err != nil {
		w.log.WarnContext(ctx, "background reconciliation scan incomplete", "attempt", job.Attempt,
			"scanned", res.Scanned, "skipped", res.Skipped, "failed", res.Failed, "error", err)
		return fmt.Errorf("reconciliation scan: %w", err)
	}
	w.log.InfoContext(ctx, "background reconciliation scan complete",
		"scanned", res.Scanned, "verified", res.Verified, "mismatch", res.Mismatch,
		"inconclusive", res.Inconclusive, "unavailable", res.Unavailable, "skipped", res.Skipped)
	return nil
}

// Config tunes the scheduler.
type Config struct {
	// SyncInterval is how often all instances are synced. Zero uses the default.
	SyncInterval time.Duration
	// ReconcileInterval is how often incomplete operations are scanned.
	ReconcileInterval time.Duration
	// ReconcileBatch bounds operations inspected per scan.
	ReconcileBatch int
	// RunOnStart enqueues a sync as soon as the scheduler starts.
	RunOnStart bool
}

// Client owns the River client lifecycle.
type Client struct {
	river *river.Client[pgx.Tx]
	log   *slog.Logger
}

// New applies River's own migrations to the FlowGuard database and builds a
// client with the n8n sync workers and a periodic fan-out job.
func New(ctx context.Context, pool *pgxpool.Pool, syncer Syncer, log *slog.Logger, cfg Config) (*Client, error) {
	return NewWithReconciler(ctx, pool, syncer, nil, log, cfg)
}

// NewWithReconciler is New plus an optional bounded reconciliation scanner. The
// scanner is wired as its own periodic job only when provided.
func NewWithReconciler(ctx context.Context, pool *pgxpool.Pool, syncer Syncer, scanner ReconcileScanner, log *slog.Logger, cfg Config) (*Client, error) {
	if pool == nil || syncer == nil {
		return nil, errors.New("jobs: pool and syncer are required")
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	interval := cfg.SyncInterval
	if interval <= 0 {
		interval = DefaultSyncInterval
	}
	if interval < time.Second {
		return nil, errors.New("jobs: sync interval must be at least 1s")
	}
	reconcileInterval := cfg.ReconcileInterval
	if reconcileInterval <= 0 {
		reconcileInterval = DefaultReconcileInterval
	}
	if scanner != nil && reconcileInterval < time.Second {
		return nil, errors.New("jobs: reconcile interval must be at least 1s")
	}
	batch := cfg.ReconcileBatch
	if batch <= 0 {
		batch = DefaultReconcileBatch
	}
	if batch > 100 {
		return nil, errors.New("jobs: reconcile batch must be at most 100")
	}

	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	if err != nil {
		return nil, fmt.Errorf("jobs: river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return nil, fmt.Errorf("jobs: apply river migrations: %w", err)
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, &syncWorker{syncer: syncer, log: log})
	river.AddWorker(workers, &syncAllWorker{syncer: syncer, log: log})
	periodic := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(interval),
			func() (river.JobArgs, *river.InsertOpts) { return SyncAllArgs{}, nil },
			&river.PeriodicJobOpts{ID: "n8n-sync-all", RunOnStart: cfg.RunOnStart},
		),
	}
	if scanner != nil {
		river.AddWorker(workers, &reconcileScanWorker{scanner: scanner, log: log})
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(reconcileInterval),
			func() (river.JobArgs, *river.InsertOpts) {
				return ReconcileScanArgs{MaxBatch: batch}, nil
			},
			&river.PeriodicJobOpts{ID: "reconciliation-scan", RunOnStart: cfg.RunOnStart},
		))
	}

	client, err := river.NewClient(driver, &river.Config{
		Logger: log,
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: maxWorkers},
		},
		Workers:      workers,
		PeriodicJobs: periodic,
	})
	if err != nil {
		return nil, fmt.Errorf("jobs: river client: %w", err)
	}
	return &Client{river: client, log: log}, nil
}

// Start begins processing jobs until ctx is cancelled or Stop is called.
func (c *Client) Start(ctx context.Context) error {
	if err := c.river.Start(ctx); err != nil {
		return fmt.Errorf("jobs: start: %w", err)
	}
	return nil
}

// Stop drains running jobs and shuts the client down.
func (c *Client) Stop(ctx context.Context) error {
	if err := c.river.Stop(ctx); err != nil {
		return fmt.Errorf("jobs: stop: %w", err)
	}
	return nil
}

// InsertSync enqueues an immediate sync for one instance.
func (c *Client) InsertSync(ctx context.Context, instanceID uuid.UUID) error {
	if _, err := c.river.Insert(ctx, SyncInstanceArgs{InstanceID: instanceID}, nil); err != nil {
		return fmt.Errorf("jobs: insert sync: %w", err)
	}
	return nil
}
