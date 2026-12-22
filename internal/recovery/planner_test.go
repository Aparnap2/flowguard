package recovery

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestPlannerActions(t *testing.T) {
	t.Parallel()
	planner, err := NewPlanner(DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	good := `{"event_type":"execution.succeeded"}`
	op := func(state domain.OperationState) domain.BusinessOperation {
		return domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", State: state, Version: 3}
	}
	cases := []struct {
		name       string
		in         PlanInput
		wantSafety domain.RecoverySafety
		wantAction domain.RecoveryAction
	}{
		{
			name:       "terminal verified rejects recovery",
			in:         PlanInput{Operation: op(domain.OperationStateVerified), ContractValid: true, Policy: DefaultPolicy()},
			wantSafety: domain.RecoverySafetyUnsafe, wantAction: domain.RecoveryActionRejectRecovery,
		},
		{
			name: "unsafe requires manual intervention",
			in: PlanInput{
				Operation:     op(domain.OperationStateProcessing),
				Checkpoints:   []domain.OperationCheckpoint{cp("ship", domain.CheckpointCompleted, domain.ReplaySafetyUnsafe, good)},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetyUnsafe, wantAction: domain.RecoveryActionManualIntervention,
		},
		{
			name: "unknown plans read-only reconciliation",
			in: PlanInput{
				Operation:     op(domain.OperationStateUnknown),
				Checkpoints:   []domain.OperationCheckpoint{cp("charge", domain.CheckpointUnknown, domain.ReplaySafetySafe, good)},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetyUnknown, wantAction: domain.RecoveryActionReconcileExternalState,
		},
		{
			name: "conditional requires human approval",
			in: PlanInput{
				Operation:     op(domain.OperationStateProcessing),
				Checkpoints:   []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetyConditional, good)},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetyConditional, wantAction: domain.RecoveryActionRequireHumanApproval,
		},
		{
			name: "safe with failed checkpoint retries idempotent step",
			in: PlanInput{
				Operation:     op(domain.OperationStateProcessing),
				Checkpoints:   []domain.OperationCheckpoint{cp("charge", domain.CheckpointFailed, domain.ReplaySafetySafe, good)},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetySafe, wantAction: domain.RecoveryActionRetryIdempotentStep,
		},
		{
			name: "safe with completed checkpoint resumes",
			in: PlanInput{
				Operation:     op(domain.OperationStateProcessing),
				Checkpoints:   []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetySafe, good)},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetySafe, wantAction: domain.RecoveryActionResumeFromCheckpoint,
		},
		{
			name: "safe all pending waits for dependency",
			in: PlanInput{
				Operation:     op(domain.OperationStateProcessing),
				Checkpoints:   []domain.OperationCheckpoint{cp("charge", domain.CheckpointPending, domain.ReplaySafetySafe, "")},
				ContractValid: true, Policy: DefaultPolicy(),
			},
			wantSafety: domain.RecoverySafetySafe, wantAction: domain.RecoveryActionWaitForDependency,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := planner.Decide(tc.in)
			if got.Safety != tc.wantSafety || got.Action != tc.wantAction {
				t.Fatalf("got %s/%s, want %s/%s (reason: %s)", got.Safety, got.Action, tc.wantSafety, tc.wantAction, got.Reason)
			}
			if got.Reason == "" {
				t.Fatal("decision must contain a reason")
			}
			// Deterministic across repeated calls.
			for range 5 {
				again := planner.Decide(tc.in)
				if again.Action != got.Action || again.Safety != got.Safety || again.Reason != got.Reason {
					t.Fatal("planner is not deterministic")
				}
			}
		})
	}
}

func TestPlanContentHashStableAndSensitive(t *testing.T) {
	t.Parallel()
	op := domain.BusinessOperation{ID: uuid.New(), OperationType: "n8n.test", BusinessKey: "k", Version: 1}
	d := PlanDecision{
		Safety:                 domain.RecoverySafetySafe,
		Action:                 domain.RecoveryActionResumeFromCheckpoint,
		Reason:                 "ok",
		EvidenceRefs:           []string{"b", "a"},
		LastVerifiedCheckpoint: "step-1",
		PendingCheckpoints:     []string{"step-3", "step-2"},
	}
	h1 := PlanContentHash(op, "", "v1", d)
	// Evidence refs and pending checkpoints are sorted before hashing.
	dSorted := d
	dSorted.EvidenceRefs = []string{"a", "b"}
	dSorted.PendingCheckpoints = []string{"step-2", "step-3"}
	if h2 := PlanContentHash(op, "", "v1", dSorted); h2 != h1 {
		t.Fatal("hash should be insensitive to slice ordering")
	}
	if h := PlanContentHash(op, "", "v2", d); h == h1 {
		t.Fatal("hash should change with policy version")
	}
	if h := PlanContentHash(op, "contract-v2", "v1", d); h == h1 {
		t.Fatal("hash should change with contract version")
	}
	op2 := op
	op2.Version = 2
	if h := PlanContentHash(op2, "", "v1", d); h == h1 {
		t.Fatal("hash should change with operation version")
	}
	d2 := d
	d2.Action = domain.RecoveryActionRetryIdempotentStep
	if h := PlanContentHash(op, "", "v1", d2); h == h1 {
		t.Fatal("hash should change with action")
	}
}

func TestPlannerCheckpointSummary(t *testing.T) {
	t.Parallel()
	planner, err := NewPlanner(DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	op := domain.BusinessOperation{ID: uuid.New(), State: domain.OperationStateProcessing, Version: 1}
	cps := []domain.OperationCheckpoint{
		cp("z-done", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`),
		cp("b-wait", domain.CheckpointPending, domain.ReplaySafetySafe, ""),
		cp("a-fail", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`),
		cp("a-done", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`),
	}
	d := planner.Decide(PlanInput{Operation: op, Checkpoints: cps, ContractValid: true, Policy: DefaultPolicy()})
	if d.LastVerifiedCheckpoint != "a-done" {
		t.Fatalf("last verified = %q, want a-done", d.LastVerifiedCheckpoint)
	}
	if len(d.PendingCheckpoints) != 2 || d.PendingCheckpoints[0] != "a-fail" || d.PendingCheckpoints[1] != "b-wait" {
		t.Fatalf("pending checkpoints = %v, want sorted [a-fail b-wait]", d.PendingCheckpoints)
	}
}

func TestPolicyValidation(t *testing.T) {
	t.Parallel()
	if err := DefaultPolicy().Validate(); err != nil {
		t.Fatalf("default policy invalid: %v", err)
	}
	bad := []Policy{
		{},
		{Version: "v", PlanTTL: 0, AttemptLease: time.Second, MaxAttempts: 1, MaxAttemptsPerAction: 1},
		{Version: "v", PlanTTL: time.Second, AttemptLease: 0, MaxAttempts: 1, MaxAttemptsPerAction: 1},
		{Version: "v", PlanTTL: time.Second, AttemptLease: time.Second, MaxAttempts: 0, MaxAttemptsPerAction: 1},
		{Version: "v", PlanTTL: time.Second, AttemptLease: time.Second, MaxAttempts: 2, MaxAttemptsPerAction: 5},
		{Version: "v", PlanTTL: 48 * time.Hour, AttemptLease: time.Second, MaxAttempts: 1, MaxAttemptsPerAction: 1},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestRegistryFailClosed(t *testing.T) {
	t.Parallel()
	r := NewRegistry()
	if _, ok := r.Lookup(domain.RecoveryActionRetryIdempotentStep); ok {
		t.Fatal("empty registry must not resolve executors")
	}
	if err := r.Register(nil); err == nil {
		t.Fatal("nil executor should be rejected")
	}
	if err := r.Register(&execStub{action: domain.RecoveryActionReconcileExternalState}); err == nil {
		t.Fatal("read-only action must not be registered as an executor")
	}
	if err := r.Register(&execStub{action: domain.RecoveryAction("arbitrary")}); err == nil {
		t.Fatal("unknown action must be rejected")
	}
	if err := r.Register(&execStub{action: domain.RecoveryActionRetryIdempotentStep}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(&execStub{action: domain.RecoveryActionRetryIdempotentStep}); err == nil {
		t.Fatal("duplicate action registration must fail")
	}
	if _, ok := r.Lookup(domain.RecoveryActionRetryIdempotentStep); !ok {
		t.Fatal("registered executor not found")
	}
	actions := r.Actions()
	if len(actions) != 1 || actions[0] != domain.RecoveryActionRetryIdempotentStep {
		t.Fatalf("unexpected actions: %v", actions)
	}
}
