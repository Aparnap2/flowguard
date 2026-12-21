//go:build integration

package jobs

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRiverClientRunsInsertedJob proves the durable path end to end: River's
// migrations apply, the client starts, an inserted job is worked, and Stop
// drains cleanly. It needs a PostgreSQL URL like the other integration suites.
func TestRiverClientRunsInsertedJob(t *testing.T) {
	url := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set; run make test-integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	syncer := &fakeSyncer{done: make(chan uuid.UUID, 4), errs: map[uuid.UUID]error{}}
	client, err := New(ctx, pool, syncer, testLogger(), Config{SyncInterval: time.Hour})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	id := uuid.New()
	if err := client.InsertSync(ctx, id); err != nil {
		t.Fatalf("insert: %v", err)
	}
	select {
	case got := <-syncer.done:
		if got != id {
			t.Fatalf("worked instance = %s, want %s", got, id)
		}
	case <-ctx.Done():
		t.Fatal("job was not worked before timeout")
	}
}

func TestRiverClientRunsPeriodicReconciliationScan(t *testing.T) {
	url := os.Getenv("FLOWGUARD_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FLOWGUARD_TEST_DATABASE_URL not set; run make test-integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	scanner := &fakeScanner{done: make(chan int, 4)}
	syncer := &fakeSyncer{done: make(chan uuid.UUID, 4), errs: map[uuid.UUID]error{}}
	client, err := NewWithReconciler(ctx, pool, syncer, scanner, testLogger(), Config{
		SyncInterval:      time.Hour,
		ReconcileInterval: time.Hour,
		ReconcileBatch:    9,
		RunOnStart:        true,
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	select {
	case got := <-scanner.done:
		if got != 9 {
			t.Fatalf("scan batch = %d, want 9", got)
		}
	case <-ctx.Done():
		t.Fatal("periodic reconciliation scan was not worked before timeout")
	}
}
