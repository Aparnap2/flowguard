package recovery

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func cp(name string, status domain.CheckpointStatus, safety domain.ReplaySafety, evidence string) domain.OperationCheckpoint {
	raw := json.RawMessage(evidence)
	if evidence == "" {
		raw = nil
	}
	return domain.OperationCheckpoint{
		ID:           uuid.New(),
		Name:         name,
		Status:       status,
		ReplaySafety: safety,
		Evidence:     raw,
		CreatedAt:    time.Now().UTC(),
	}
}

func TestClassifyTableDriven(t *testing.T) {
	t.Parallel()
	goodEvidence := `{"event_type":"execution.succeeded","source":"n8n"}`
	tests := []struct {
		name   string
		in     ClassificationInput
		want   domain.RecoverySafety
		reason string
	}{
		{
			name: "no side effects started",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("step-1", domain.CheckpointPending, domain.ReplaySafetySafe, "")},
				ContractValid:  true,
			},
			want: domain.RecoverySafetySafe,
		},
		{
			name: "received with no checkpoints is safe",
			in: ClassificationInput{
				OperationState: domain.OperationStateReceived,
				ContractValid:  true,
			},
			want: domain.RecoverySafetySafe,
		},
		{
			name: "side effect protected by verified idempotency",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetyConditional, goodEvidence)},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyConditional,
		},
		{
			name: "payment may have succeeded but response lost",
			in: ClassificationInput{
				OperationState: domain.OperationStateUnknown,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointUnknown, domain.ReplaySafetyConditional, goodEvidence)},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "irreversible action already confirmed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("ship", domain.CheckpointCompleted, domain.ReplaySafetyUnsafe, goodEvidence)},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnsafe,
		},
		{
			name: "missing checkpoint evidence fails closed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetySafe, "{}")},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "empty object evidence string fails closed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointFailed, domain.ReplaySafetySafe, "")},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "invalid contract fails closed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetySafe, goodEvidence)},
				ContractValid:  false,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "verified operation is unsafe to replay",
			in: ClassificationInput{
				OperationState: domain.OperationStateVerified,
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnsafe,
		},
		{
			name: "terminal failed operation is unknown",
			in: ClassificationInput{
				OperationState: domain.OperationStateFailed,
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "processing without checkpoints is unknown",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "unknown replay safety fails closed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointCompleted, domain.ReplaySafetyUnknown, goodEvidence)},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "contradictory unknown and unsafe resolves unknown",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints: []domain.OperationCheckpoint{
					cp("ship", domain.CheckpointCompleted, domain.ReplaySafetyUnsafe, goodEvidence),
					cp("charge", domain.CheckpointUnknown, domain.ReplaySafetySafe, goodEvidence),
				},
				ContractValid: true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "unrecognised checkpoint status fails closed",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints:    []domain.OperationCheckpoint{cp("charge", domain.CheckpointStatus("bogus"), domain.ReplaySafetySafe, goodEvidence)},
				ContractValid:  true,
			},
			want: domain.RecoverySafetyUnknown,
		},
		{
			name: "all recorded effects safely replayable",
			in: ClassificationInput{
				OperationState: domain.OperationStateProcessing,
				Checkpoints: []domain.OperationCheckpoint{
					cp("a", domain.CheckpointCompleted, domain.ReplaySafetySafe, goodEvidence),
					cp("b", domain.CheckpointFailed, domain.ReplaySafetySafe, goodEvidence),
				},
				ContractValid: true,
			},
			want: domain.RecoverySafetySafe,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Classify(tc.in)
			if got.Safety != tc.want {
				t.Fatalf("safety = %q, want %q (reason: %s)", got.Safety, tc.want, got.Reason)
			}
			if got.Reason == "" {
				t.Fatal("classification must include a reason")
			}
			if !got.Safety.Valid() {
				t.Fatalf("invalid safety %q", got.Safety)
			}
		})
	}
}

func TestClassifyIsDeterministicAndSortsEvidenceRefs(t *testing.T) {
	t.Parallel()
	in := ClassificationInput{
		OperationState: domain.OperationStateProcessing,
		Checkpoints: []domain.OperationCheckpoint{
			cp("b", domain.CheckpointCompleted, domain.ReplaySafetySafe, `{"ok":true}`),
			cp("a", domain.CheckpointFailed, domain.ReplaySafetySafe, `{"ok":false}`),
		},
		ContractValid: true,
	}
	first := Classify(in)
	for range 10 {
		next := Classify(in)
		if next.Safety != first.Safety || next.Reason != first.Reason {
			t.Fatal("classification is not deterministic")
		}
		if len(next.EvidenceRefs) != len(first.EvidenceRefs) {
			t.Fatal("evidence ref count changed")
		}
		for i := range next.EvidenceRefs {
			if next.EvidenceRefs[i] != first.EvidenceRefs[i] {
				t.Fatal("evidence ref ordering is not stable")
			}
			if i > 0 && next.EvidenceRefs[i-1] > next.EvidenceRefs[i] {
				t.Fatal("evidence refs are not sorted")
			}
		}
	}
}
