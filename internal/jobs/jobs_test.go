package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/n8n"
	"github.com/Aparnap2/flowguard/internal/reconciliation"
)

type fakeScanner struct {
	mu     sync.Mutex
	result reconciliation.ScanResult
	err    error
	calls  int
	batch  int
	done   chan int
}

func (f *fakeScanner) Scan(_ context.Context, maxBatch int) (reconciliation.ScanResult, error) {
	f.mu.Lock()
	f.calls++
	f.batch = maxBatch
	f.mu.Unlock()
	if f.done != nil {
		select {
		case f.done <- maxBatch:
		default:
		}
	}
	return f.result, f.err
}

type fakeSyncer struct {
	instances []domain.N8NInstance
	synced    []uuid.UUID
	errs      map[uuid.UUID]error
	listErr   error
	done      chan uuid.UUID
}

func (f *fakeSyncer) Sync(_ context.Context, id uuid.UUID) (n8n.SyncResult, error) {
	f.synced = append(f.synced, id)
	if f.done != nil {
		f.done <- id
	}
	if err := f.errs[id]; err != nil {
		return n8n.SyncResult{}, err
	}
	return n8n.SyncResult{Workflows: 1, Executions: 2}, nil
}

func (f *fakeSyncer) List(context.Context) ([]domain.N8NInstance, error) {
	return f.instances, f.listErr
}

func newJob[T river.JobArgs](args T, attempt int) *river.Job[T] {
	return &river.Job[T]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: args.Kind(), Attempt: attempt, State: rivertype.JobStateRunning},
		Args:   args,
	}
}

func TestSyncWorker(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	syncer := &fakeSyncer{errs: map[uuid.UUID]error{}}
	worker := &syncWorker{syncer: syncer, log: testLogger()}

	if err := worker.Work(context.Background(), newJob(SyncInstanceArgs{InstanceID: id}, 1)); err != nil {
		t.Fatalf("work: %v", err)
	}
	if len(syncer.synced) != 1 || syncer.synced[0] != id {
		t.Fatalf("synced = %v", syncer.synced)
	}

	syncer.errs[id] = errors.New("n8n unreachable")
	if err := worker.Work(context.Background(), newJob(SyncInstanceArgs{InstanceID: id}, 2)); err == nil {
		t.Fatal("expected error to propagate for River retry")
	}
	if worker.Timeout(nil) != jobTimeout {
		t.Fatalf("timeout = %v", worker.Timeout(nil))
	}
}

func TestSyncAllWorker(t *testing.T) {
	t.Parallel()
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	syncer := &fakeSyncer{
		instances: []domain.N8NInstance{{ID: a}, {ID: b}, {ID: c}},
		errs:      map[uuid.UUID]error{b: errors.New("boom")},
	}
	worker := &syncAllWorker{syncer: syncer, log: testLogger()}

	err := worker.Work(context.Background(), newJob(SyncAllArgs{}, 1))
	if err == nil {
		t.Fatal("expected joined error for failed instance")
	}
	if len(syncer.synced) != 3 {
		t.Fatalf("synced = %v, want all instances attempted", syncer.synced)
	}

	syncer.listErr = errors.New("db down")
	if err := worker.Work(context.Background(), newJob(SyncAllArgs{}, 1)); !errors.Is(err, syncer.listErr) {
		t.Fatalf("list error = %v", err)
	}
}

func TestArgsKindsAndRetryCaps(t *testing.T) {
	t.Parallel()
	if (SyncInstanceArgs{}).Kind() != "n8n.sync_instance" || (SyncAllArgs{}).Kind() != "n8n.sync_all" {
		t.Fatal("unexpected job kinds")
	}
	if got := (SyncInstanceArgs{}).InsertOpts().MaxAttempts; got != 3 {
		t.Fatalf("sync max attempts = %d", got)
	}
	if got := (SyncAllArgs{}).InsertOpts().MaxAttempts; got != 3 {
		t.Fatalf("sync-all max attempts = %d", got)
	}
	// A unique periodic job is never inserted again after the first run
	// completes, because River's default unique states include completed.
	if opts := (SyncAllArgs{}).InsertOpts(); opts.UniqueOpts.ByArgs || opts.UniqueOpts.ByQueue || len(opts.UniqueOpts.ByState) > 0 {
		t.Fatalf("sync-all must not be unique: %+v", opts.UniqueOpts)
	}
}

func TestReconcileScanWorker(t *testing.T) {
	t.Parallel()
	scanner := &fakeScanner{result: reconciliation.ScanResult{Scanned: 2, Verified: 1, Inconclusive: 1}}
	worker := &reconcileScanWorker{scanner: scanner, log: testLogger()}
	args := ReconcileScanArgs{MaxBatch: 7}
	if args.Kind() != "reconciliation.scan" {
		t.Fatalf("kind = %q", args.Kind())
	}
	if got := args.InsertOpts().MaxAttempts; got != 3 {
		t.Fatalf("reconcile max attempts = %d", got)
	}
	if opts := args.InsertOpts(); opts.UniqueOpts.ByArgs || opts.UniqueOpts.ByQueue || len(opts.UniqueOpts.ByState) > 0 {
		t.Fatalf("reconcile scan must not be unique: %+v", opts.UniqueOpts)
	}
	if worker.Timeout(nil) != jobTimeout {
		t.Fatalf("timeout = %v", worker.Timeout(nil))
	}
	if err := worker.Work(context.Background(), newJob(args, 1)); err != nil {
		t.Fatalf("work: %v", err)
	}
	if scanner.calls != 1 || scanner.batch != 7 {
		t.Fatalf("scanner calls=%d batch=%d", scanner.calls, scanner.batch)
	}
	scanner.err = errors.New("db unavailable")
	if err := worker.Work(context.Background(), newJob(args, 2)); !errors.Is(err, scanner.err) {
		t.Fatalf("scan error = %v, want wrapped scanner error", err)
	}
}

func TestNewValidatesInputs(t *testing.T) {
	t.Parallel()
	if _, err := New(context.Background(), nil, &fakeSyncer{}, nil, Config{}); err == nil {
		t.Fatal("nil pool accepted")
	}
	if _, err := NewWithReconciler(context.Background(), nil, &fakeSyncer{}, &fakeScanner{}, nil, Config{}); err == nil {
		t.Fatal("nil pool accepted with reconciler")
	}
}
