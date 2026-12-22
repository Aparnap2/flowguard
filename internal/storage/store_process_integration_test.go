//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestProcessGraphPersistedEdgeCasesAndCounts(t *testing.T) {
	store, ctx := integrationStore(t)

	// 1. Empty dataset returns zero nodes/edges cleanly.
	empty, err := store.GetProcessGraph(ctx, "")
	if err != nil {
		t.Fatalf("empty process graph: %v", err)
	}
	if len(empty.Nodes) != 0 || len(empty.Edges) != 0 {
		t.Fatalf("expected empty graph, got %d nodes / %d edges", len(empty.Nodes), len(empty.Edges))
	}

	// 2. Seed two operation types with:
	//    - branching terminal outcomes (verified, unknown)
	//    - duplicate transitions (processing -> verifying -> processing -> verifying)
	//    - out-of-order occurred_at timestamps
	//    - empty from_state mapped to "start"
	opA, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "retail.fulfillment",
		BusinessKey:   "ORD-P1",
		CorrelationID: "corr-p1",
		Actor:         "system",
	})
	if err != nil {
		t.Fatal(err)
	}
	opB, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "retail.fulfillment",
		BusinessKey:   "ORD-P2",
		CorrelationID: "corr-p2",
		Actor:         "system",
	})
	if err != nil {
		t.Fatal(err)
	}
	opC, _, err := store.OpenOperation(ctx, OpenOperationParams{
		OperationType: "invoice.sync",
		BusinessKey:   "INV-P3",
		CorrelationID: "corr-p3",
		Actor:         "system",
	})
	if err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	insert := func(opID any, fromState, toState string, offset time.Duration) {
		t.Helper()
		_, iErr := store.pool.Exec(ctx,
			`INSERT INTO operation_transitions (operation_id, from_state, to_state, reason, actor, occurred_at)
			 VALUES ($1, $2, $3, 'test', 'integration', $4)`,
			opID, fromState, toState, base.Add(offset),
		)
		if iErr != nil {
			t.Fatalf("insert transition %s->%s: %v", fromState, toState, iErr)
		}
	}

	// opA: duplicate transition verifying -> verified inserted? Plus out-of-order timestamps.
	insert(opA.ID, "received", "processing", 10*time.Second)
	insert(opA.ID, "processing", "verifying", 5*time.Second) // intentionally out of order
	insert(opA.ID, "verifying", "processing", 20*time.Second)
	insert(opA.ID, "processing", "verifying", 25*time.Second) // duplicate edge for same op
	insert(opA.ID, "verifying", "verified", 30*time.Second)

	// opB: skip-column transition straight to unknown.
	insert(opB.ID, "received", "processing", 1*time.Second)
	insert(opB.ID, "processing", string(domain.OperationStateUnknown), 2*time.Second)

	// opC: separate operation_type for filter check.
	insert(opC.ID, "received", "failed", 3*time.Second)

	// 3. Unfiltered graph matches exact SQL totals.
	all, err := store.GetProcessGraph(ctx, "")
	if err != nil {
		t.Fatalf("all process graph: %v", err)
	}
	if len(all.AvailableTypes) != 2 {
		t.Fatalf("expected 2 available types, got %v", all.AvailableTypes)
	}

	var sqlTransitions int64
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM operation_transitions`).Scan(&sqlTransitions); err != nil {
		t.Fatal(err)
	}
	var graphTransitions int64
	for _, e := range all.Edges {
		graphTransitions += e.TransitionCount
	}
	if graphTransitions != sqlTransitions {
		t.Fatalf("edge sum %d != SQL transition count %d", graphTransitions, sqlTransitions)
	}

	// 4. Filtered graph for retail.fulfillment excludes invoice.sync.
	retail, err := store.GetProcessGraph(ctx, "retail.fulfillment")
	if err != nil {
		t.Fatalf("retail process graph: %v", err)
	}
	edgeMap := make(map[string]domain.ProcessEdge, len(retail.Edges))
	for _, e := range retail.Edges {
		edgeMap[e.FromState+"->"+e.ToState] = e
	}
	if e := edgeMap["processing->verifying"]; e.TransitionCount != 2 || e.OperationCount != 1 {
		t.Fatalf("expected processing->verifying (2 hits, 1 op), got %+v", e)
	}
	if e := edgeMap["processing->unknown"]; e.TransitionCount != 1 || e.OperationCount != 1 {
		t.Fatalf("expected processing->unknown (1 hit, 1 op), got %+v", e)
	}
	if _, leaked := edgeMap["received->failed"]; leaked {
		t.Fatalf("invoice.sync edge leaked into retail.fulfillment graph")
	}
	if e := edgeMap["start->received"]; e.TransitionCount != 2 || e.OperationCount != 2 {
		t.Fatalf("expected start->received (2 hits, 2 ops), got %+v", e)
	}
}
