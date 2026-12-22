package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

func recoveryRendererBase(role domain.Role) webui.BaseData {
	user := &domain.User{Email: string(role) + "@example.com", Role: role, DisplayName: "Operator"}
	return webui.BaseData{
		Title: "Recovery Center", Active: "recovery", Version: "test", Env: "development",
		CSRF: "csrf-token", User: user,
		CanManageUsers: role.CanManageUsers(),
	}
}

func renderRecoveryComponent(t *testing.T, comp templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	if err := comp.Render(t.Context(), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	return buf.String()
}

func TestRecoveryQueueTemplatePopulatedEmptyAndError(t *testing.T) {
	populated := webui.RecoveryQueuePage(webui.RecoveryQueueData{
		BaseData:      recoveryRendererBase(domain.RoleOwner),
		SelectedState: "",
		CanManage:     true,
		StateOptions: []webui.RecoveryStateOption{
			{Value: "", Label: "Needs attention (all non-verified)", Selected: true},
			{Value: "unknown", Label: "unknown"},
		},
		Items: []webui.RecoveryQueueRow{{
			OperationID: uuid.NewString(), OperationType: "n8n.order", BusinessKey: "order-1",
			State: "processing", StateClass: "pill-off", Version: 2,
			CheckpointSummary: "1/2 complete, 1 failed", CheckpointClass: "pill-warn",
			LatestPlanLabel: "proposed", LatestPlanClass: "pill-warn", LatestPlanDetail: "retry_idempotent_step · abcdef12",
			LatestAttemptLabel: "failed · action_not_registered", LatestAttemptClass: "pill-bad",
			LatestReconciliationLabel: "inconclusive", LatestReconciliationClass: "pill-warn",
			LatestReconciliationDetail: "abcdef12 · details", UpdatedAt: "2026-12-21 10:00",
		}},
	})
	out := renderRecoveryComponent(t, populated)
	for _, want := range []string{"Recovery Center", "n8n.order", "order-1", "1/2 complete, 1 failed", "retry_idempotent_step", "action_not_registered", "inconclusive", `href="/recovery/`} {
		if !strings.Contains(out, want) {
			t.Errorf("populated queue missing %q", want)
		}
	}
	if !strings.Contains(out, `href="/recovery" class="side-link active"`) && !strings.Contains(out, `class="side-link active" href="/recovery"`) {
		t.Error("Recovery navigation entry is not active")
	}

	empty := webui.RecoveryQueuePage(webui.RecoveryQueueData{
		BaseData:     recoveryRendererBase(domain.RoleViewer),
		StateOptions: []webui.RecoveryStateOption{{Value: "", Label: "Needs attention (all non-verified)", Selected: true}},
	})
	out = renderRecoveryComponent(t, empty)
	if !strings.Contains(out, "No operations need attention.") {
		t.Fatalf("empty queue missing empty state: %s", out)
	}
	if strings.Contains(out, "No recovery plans") {
		t.Fatal("empty queue rendered detail-only content")
	}

	errorData := webui.RecoveryQueueData{
		BaseData:      recoveryRendererBase(domain.RoleOwner),
		SelectedState: "verified",
		StateOptions:  []webui.RecoveryStateOption{{Value: "verified", Label: "verified", Selected: true}},
	}
	errorData.Error = "Could not load <script>queue</script>."
	out = renderRecoveryComponent(t, webui.RecoveryQueuePage(errorData))
	if !strings.Contains(out, `id="error-banner"`) || !strings.Contains(out, "No operations match this filter.") {
		t.Fatalf("error queue missing banner/filtered empty state: %s", out)
	}
	if strings.Contains(out, "<script>queue</script>") || !strings.Contains(out, "&lt;script&gt;queue&lt;/script&gt;") {
		t.Fatalf("error text not escaped: %s", out)
	}
}

func TestRecoveryDetailTemplateEscapesEvidenceAndHonoursRoles(t *testing.T) {
	huge := strings.Repeat("Z", 3000)
	evidence := boundedEvidence([]byte(`{"api_token":"super-secret","payload":"` + huge + `","html":"<script>alert(1)</script>"}`))
	planID := uuid.NewString()
	opID := uuid.NewString()
	ownerData := webui.RecoveryDetailData{
		BaseData:  recoveryRendererBase(domain.RoleOwner),
		CanManage: true,
		Operation: webui.RecoveryOperationView{
			ID: opID, OperationType: "n8n.order", BusinessKey: `key-<escaped>`,
			State: "processing", StateClass: "pill-off", Version: 2,
			OutcomeSummary: "pending", CorrelationID: "corr-1", OpenedAt: "today", ClosedAt: "—", UpdatedAt: "today",
			CanReconcile: true,
		},
		Classification: webui.RecoveryClassificationView{
			Available: true, Safety: "conditional", SafetyClass: "pill-warn",
			Action: "retry_idempotent_step", ActionClass: "pill-ok",
			Reason: "requires verified idempotency", EvidenceRefs: []string{"cp:1"},
			LastVerifiedCheckpoint: "step-1", PendingCheckpoints: []string{"step-2", "… more refs omitted"},
		},
		Checkpoints: []webui.RecoveryCheckpointRow{{
			Name: "step-1", Status: "failed", StatusClass: "pill-bad",
			ReplaySafety: "safe", ReplayClass: "pill-ok",
			ExternalRef: `<img src=x onerror=alert(1)>`, Evidence: evidence,
			VerifiedAt: "—", UpdatedAt: "today",
		}},
		Plans: []webui.RecoveryPlanRow{
			{
				ID: uuid.NewString(), Version: 4, OperationVersion: 2,
				Status: "proposed", StatusClass: "pill-warn",
				Safety: "safe", SafetyClass: "pill-ok",
				Action: "resume_from_checkpoint", ActionClass: "pill-ok",
				DecisionReason: "safe checkpoint resume",
				PolicyVersion:  "recovery-policy/v1", ContentHash: "hash-proposed",
				CreatedAt: "now", ExpiresAt: "later",
				CanApprove: true,
			},
			{
				ID: planID, Version: 3, OperationVersion: 2,
				Status: "approved", StatusClass: "pill-ok",
				Safety: "conditional", SafetyClass: "pill-warn",
				Action: "retry_idempotent_step", ActionClass: "pill-ok",
				DecisionReason: "requires verified idempotency",
				PolicyVersion:  "recovery-policy/v1", ContentHash: "hash-123",
				LastVerifiedCheckpoint: "step-1", PendingCheckpoints: "step-2",
				EvidenceRefs: "cp:1", CreatedAt: "now", ExpiresAt: "later",
				ApprovedBy: "owner@example.com", ApprovedAt: "now",
				CanApprove: false, CanExecute: true, ExecuteRequiresKey: true,
			},
		},
		Attempts: []webui.RecoveryAttemptRow{{
			ID: uuid.NewString(), PlanID: planID[:8], RequestKey: "idem-1",
			SourceOperationVersion: 2, PolicyVersion: "recovery-policy/v1",
			Safety: "conditional", SafetyClass: "pill-warn",
			Action: "retry_idempotent_step", ActionClass: "pill-ok",
			Status: "failed", StatusClass: "pill-bad", ErrorClass: "action_not_registered",
			DecisionReason: "failed closed", EvidenceRefs: "cp:1",
			Initiator: "owner@example.com", CorrelationID: "corr-1",
			StartedAt: "now", CompletedAt: "now",
		}},
		Reconciliations: []webui.RecoveryReconciliationRow{{
			ID: uuid.NewString(), Strategy: "checkpoint-evidence/v1",
			Status: "completed", StatusClass: "pill-ok",
			Outcome: "inconclusive", OutcomeClass: "pill-warn", Attempt: 1,
			Detail: "checkpoints are not all complete", Expected: `{"operation_type":"n8n.order"}`,
			Observed: evidence, StartedAt: "now", CompletedAt: "now",
		}},
		Transitions: []webui.RecoveryTransitionRow{{
			FromState: "validating", ToState: "processing", Reason: `<b>transition</b>`, Actor: "system", OccurredAt: "now",
		}},
	}
	out := renderRecoveryComponent(t, webui.RecoveryDetailPage(ownerData))
	for _, want := range []string{
		"Recovery plans", "Recovery attempts", "Reconciliation history", "State transitions",
		"Replay actions require a registered executor", "never execute side effects",
		"Idempotency key", "required for conditional plans", `required maxlength="200"`,
		`name="expected_version"`, "key-&lt;escaped&gt;", "transition", "[redacted]",
		"Next step and scope", "Verification scope and limits", "external state not queried",
		"checkpoint-evidence/v1", "does not query external providers", "Not implemented yet",
		"External ambiguity", "does not assume a timeout means failure",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("owner detail missing %q", want)
		}
	}
	for _, forbidden := range []string{"super-secret", "<script>alert", "<img src=x", `<b>transition</b>`, huge} {
		if strings.Contains(out, forbidden) {
			t.Errorf("owner detail leaked/unescaped %q", forbidden)
		}
	}
	if !strings.Contains(out, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Error("escaped external reference missing")
	}
	if !strings.Contains(out, "truncated") {
		t.Error("bounded evidence marker missing")
	}

	// Member/viewer detail exposes no mutation controls for plans, approval,
	// execution, or reconciliation, but still shows read-only preview.
	memberData := ownerData
	memberData.BaseData = recoveryRendererBase(domain.RoleViewer)
	memberData.CanManage = false
	memberData.Plans = []webui.RecoveryPlanRow{{
		ID: planID, Version: 1, OperationVersion: 2, Status: "proposed", StatusClass: "pill-warn",
		Safety: "safe", SafetyClass: "pill-ok", Action: "retry_idempotent_step", ActionClass: "pill-ok",
		CreatedAt: "now", ExpiresAt: "later", CanApprove: true, CanExecute: true,
	}}
	out = renderRecoveryComponent(t, webui.RecoveryDetailPage(memberData))
	for _, forbidden := range []string{"Create recovery plan", "Run read-only reconciliation", "Approve plan", "Execute plan", `name="expected_version"`, `name="request_key"`} {
		if strings.Contains(out, forbidden) {
			t.Errorf("viewer detail contains mutation control %q", forbidden)
		}
	}
	if !strings.Contains(out, "Owner or admin role is required") || !strings.Contains(out, "Preview classification") {
		t.Error("viewer detail missing read-only explanation or preview control")
	}

	// Empty detail sections render explicit empty states and unavailable
	// classification stays fail-closed.
	emptyData := webui.RecoveryDetailData{
		BaseData: recoveryRendererBase(domain.RoleViewer),
		Operation: webui.RecoveryOperationView{
			ID: opID, OperationType: "n8n.empty", BusinessKey: "k", State: "failed",
			StateClass: "pill-bad", Version: 1, OpenedAt: "today", ClosedAt: "today", UpdatedAt: "today",
		},
		Classification: webui.RecoveryClassificationView{Available: false, Error: "Classification is unavailable; recovery decisions fail closed."},
	}
	emptyData.Error = "Could not load recovery history."
	out = renderRecoveryComponent(t, webui.RecoveryDetailPage(emptyData))
	for _, want := range []string{
		"No checkpoints recorded", "No recovery plans have been created",
		"No recovery attempts recorded", "No reconciliation attempts recorded",
		"No state transitions recorded", "Classification is unavailable; recovery decisions fail closed.",
		"Could not load recovery history.", `id="error-banner"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty detail missing %q", want)
		}
	}
}
