//go:build integration

package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestN8NInstanceLifecycle(t *testing.T) {
	store, ctx := integrationStore(t)

	owner, err := store.CreateUser(ctx, CreateUserParams{
		Email: "m2@example.com", PasswordHash: "x", Role: domain.RoleOwner,
		Audit: domain.AuditEvent{Action: "user.created"},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	inst, err := store.CreateInstance(ctx, CreateInstanceParams{
		ID: uuid.New(), Name: "local n8n", BaseURL: "http://127.0.0.1:5678",
		APIKeyCiphertext: []byte("ciphertext"), Status: domain.InstanceStatusPending,
		CreatedBy: &owner.ID,
		Audit:     domain.AuditEvent{ActorUserID: &owner.ID, Action: "n8n.instance.created"},
	})
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if inst.ID == uuid.Nil || inst.Status != domain.InstanceStatusPending || inst.LastCheckedAt != nil {
		t.Fatalf("unexpected instance: %+v", inst)
	}
	audits, err := store.RecentAudit(ctx, 5)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if audits[0].Action != "n8n.instance.created" || audits[0].TargetType != "n8n_instance" || audits[0].TargetID != inst.ID.String() {
		t.Fatalf("instance audit = %+v", audits[0])
	}

	// Base URL is unique per instance.
	if _, err := store.CreateInstance(ctx, CreateInstanceParams{
		ID: uuid.New(), Name: "dup", BaseURL: "http://127.0.0.1:5678", APIKeyCiphertext: []byte("x"),
		Status: domain.InstanceStatusPending, Audit: domain.AuditEvent{Action: "n8n.instance.created"},
	}); err == nil {
		t.Fatal("duplicate base URL accepted")
	}

	if _, err := store.FindInstanceByBaseURL(ctx, "http://127.0.0.1:5678"); err != nil {
		t.Fatalf("find by base url: %v", err)
	}
	if _, err := store.FindInstanceByBaseURL(ctx, "http://nope:5678"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing instance err = %v", err)
	}

	if err := store.UpdateInstanceStatus(ctx, inst.ID, domain.InstanceStatusConnected, ""); err != nil {
		t.Fatalf("update status: %v", err)
	}
	if err := store.UpdateInstanceStatus(ctx, inst.ID, "bogus", ""); err == nil {
		t.Fatal("invalid status accepted")
	}
	got, err := store.GetInstance(ctx, inst.ID)
	if err != nil || got.Status != domain.InstanceStatusConnected || got.LastCheckedAt == nil {
		t.Fatalf("after update: %+v err=%v", got, err)
	}

	list, err := store.ListInstances(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list instances = %d err=%v", len(list), err)
	}
}

func TestN8NSyncSnapshot(t *testing.T) {
	store, ctx := integrationStore(t)

	inst, err := store.CreateInstance(ctx, CreateInstanceParams{
		ID: uuid.New(), Name: "sync", BaseURL: "http://127.0.0.1:5678", APIKeyCiphertext: []byte("x"),
		Status: domain.InstanceStatusConnected,
		Audit:  domain.AuditEvent{Action: "n8n.instance.created"},
	})
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}
	started := time.Date(2026, 12, 4, 4, 43, 35, 0, time.UTC)
	first := SyncInstanceParams{
		InstanceID: inst.ID,
		Workflows: []domain.N8NWorkflow{
			{ExternalID: "wf-1", Name: "Healthy", Active: true, ActiveVersionID: "av-1", VersionID: "v-1", TriggerCount: 1},
			{ExternalID: "wf-2", Name: "Broken", Active: false},
		},
		Executions: []domain.N8NExecution{
			{ExternalID: "177", WorkflowExternalID: "wf-1", Status: "success", Mode: "webhook", StartedAt: started, StoppedAt: started.Add(time.Second), Finished: true, WorkflowVersionID: "v-1"},
			{ExternalID: "176", WorkflowExternalID: "wf-1", Status: "running", Mode: "webhook", StartedAt: started},
			{ExternalID: "175", WorkflowExternalID: "wf-2", Status: "crashed", Mode: "webhook", StartedAt: started, RetryOf: "170", RetrySuccessID: "177"},
		},
	}
	if err := store.SyncInstance(ctx, first); err != nil {
		t.Fatalf("sync 1: %v", err)
	}
	// Re-running the same snapshot is idempotent (unique per instance+external id).
	if err := store.SyncInstance(ctx, first); err != nil {
		t.Fatalf("sync 1 repeat: %v", err)
	}

	wfs, err := store.ListWorkflowsByInstance(ctx, inst.ID)
	if err != nil || len(wfs) != 2 {
		t.Fatalf("workflows = %d err=%v", len(wfs), err)
	}
	if wfs[0].ExternalID != "wf-1" || !wfs[0].IsPresent || wfs[0].ActiveVersionID != "av-1" || wfs[0].VersionID != "v-1" {
		t.Fatalf("workflow 0 = %+v", wfs[0])
	}

	exs, err := store.ListExecutionsByInstance(ctx, inst.ID)
	if err != nil || len(exs) != 3 {
		t.Fatalf("executions = %d err=%v", len(exs), err)
	}
	nonTerminal, err := store.ListNonTerminalExecutions(ctx, inst.ID)
	if err != nil || len(nonTerminal) != 1 || nonTerminal[0].ExternalID != "176" {
		t.Fatalf("non-terminal = %+v err=%v", nonTerminal, err)
	}
	byExt := map[string]domain.N8NExecution{}
	for _, ex := range exs {
		byExt[ex.ExternalID] = ex
	}
	if ex := byExt["175"]; ex.RetryOf != "170" || ex.RetrySuccessID != "177" || ex.Finished {
		t.Fatalf("execution 175 = %+v", ex)
	}

	// Second snapshot: wf-2 vanished, 176 finished. No duplicate rows appear.
	if err := store.SyncInstance(ctx, SyncInstanceParams{
		InstanceID: inst.ID,
		Workflows:  []domain.N8NWorkflow{{ExternalID: "wf-1", Name: "Healthy renamed", Active: true}},
		Executions: []domain.N8NExecution{{ExternalID: "176", WorkflowExternalID: "wf-1", Status: "error", Mode: "webhook", StartedAt: started, Finished: true}},
	}); err != nil {
		t.Fatalf("sync 2: %v", err)
	}
	wfs, _ = store.ListWorkflowsByInstance(ctx, inst.ID)
	if len(wfs) != 2 {
		t.Fatalf("workflows after second sync = %d", len(wfs))
	}
	for _, wf := range wfs {
		switch wf.ExternalID {
		case "wf-1":
			if !wf.IsPresent || wf.Name != "Healthy renamed" || wf.ActiveVersionID != "" {
				t.Fatalf("wf-1 after sync = %+v", wf)
			}
		case "wf-2":
			if wf.IsPresent {
				t.Fatalf("wf-2 should be absent: %+v", wf)
			}
		}
	}
	exs, _ = store.ListExecutionsByInstance(ctx, inst.ID)
	if len(exs) != 3 {
		t.Fatalf("executions after second sync = %d, want 3", len(exs))
	}
	if nonTerminal, _ = store.ListNonTerminalExecutions(ctx, inst.ID); len(nonTerminal) != 0 {
		t.Fatalf("non-terminal after finish = %+v", nonTerminal)
	}

	// Deleting the instance cascades to its workflows and executions.
	if err := store.DeleteInstance(ctx, DeleteInstanceParams{ID: inst.ID, Audit: domain.AuditEvent{Action: "n8n.instance.deleted"}}); err != nil {
		t.Fatalf("delete instance: %v", err)
	}
	if _, err := store.GetInstance(ctx, inst.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted instance still found: %v", err)
	}
	var workflowsLeft, executionsLeft int
	if err := store.Pool().QueryRow(ctx, "SELECT (SELECT count(*) FROM n8n_workflows), (SELECT count(*) FROM n8n_executions)").Scan(&workflowsLeft, &executionsLeft); err != nil {
		t.Fatalf("count leftovers: %v", err)
	}
	if workflowsLeft != 0 || executionsLeft != 0 {
		t.Fatalf("cascade left workflows=%d executions=%d", workflowsLeft, executionsLeft)
	}
}

func TestN8NInstanceRequiresValidStatus(t *testing.T) {
	store, ctx := integrationStore(t)
	inst, err := store.CreateInstance(ctx, CreateInstanceParams{
		ID: uuid.New(), Name: "x", BaseURL: "http://127.0.0.1:5678", APIKeyCiphertext: []byte("x"),
		Status: domain.InstanceStatusPending, Audit: domain.AuditEvent{Action: "n8n.instance.created"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// The database check constraint is the final guard even if callers bypass validation.
	if _, err := store.Pool().Exec(ctx, "UPDATE n8n_instances SET status = 'bogus' WHERE id = $1", inst.ID); err == nil {
		t.Fatal("database accepted invalid instance status")
	}
}
