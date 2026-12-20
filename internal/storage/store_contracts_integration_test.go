//go:build integration

package storage

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
)

func TestContractsLifecycleAndRegressionPersistence(t *testing.T) {
	store, ctx := integrationStore(t)

	owner, err := store.CreateUser(ctx, CreateUserParams{
		Email: "m3@example.com", PasswordHash: "x", Role: domain.RoleOwner,
		Audit: domain.AuditEvent{Action: "user.created"},
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	c, v1, err := store.CreateContract(ctx, CreateContractParams{
		ID:                 uuid.New(),
		VersionID:          uuid.New(),
		Name:               "Invoice contract",
		Description:        "Checks invoice output",
		WorkflowExternalID: "wf-123",
		Rules:              json.RawMessage(`[{"id":"r1","kind":"exact","expected":{"ok":true}}]`),
		ContentHash:        "hash-v1",
		CreatedBy:          &owner.ID,
		Audit:              domain.AuditEvent{ActorUserID: &owner.ID, Action: "contract.created"},
	})
	if err != nil {
		t.Fatalf("create contract: %v", err)
	}
	if c.LatestVersion != 1 || v1.Version != 1 {
		t.Fatalf("unexpected v1: %+v %+v", c, v1)
	}

	// Update creates immutable v2 while preserving v1.
	c2, v2, err := store.UpdateContract(ctx, UpdateContractParams{
		ContractID:         c.ID,
		VersionID:          uuid.New(),
		Name:               "Invoice contract v2",
		Description:        "Updated",
		WorkflowExternalID: "wf-123",
		Rules:              json.RawMessage(`[{"id":"r1","kind":"exact","expected":{"ok":true}},{"id":"r2","kind":"regex","pattern":"^ok$"}]`),
		ContentHash:        "hash-v2",
		UpdatedBy:          &owner.ID,
		Audit:              domain.AuditEvent{ActorUserID: &owner.ID, Action: "contract.updated"},
	})
	if err != nil {
		t.Fatalf("update contract: %v", err)
	}
	if c2.LatestVersion != 2 || v2.Version != 2 {
		t.Fatalf("unexpected v2: %+v %+v", c2, v2)
	}
	versions, err := store.ListContractVersions(ctx, c.ID)
	if err != nil || len(versions) != 2 || versions[0].Version != 2 || versions[1].Version != 1 {
		t.Fatalf("list versions = %+v err=%v", versions, err)
	}

	// No passing run yet.
	if _, err := store.GetLastPassingContractRun(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound before any pass, got %v", err)
	}

	// Persist passing run.
	passRun, err := store.CreateContractRun(ctx, CreateContractRunParams{
		ID:                uuid.New(),
		ContractID:        c.ID,
		ContractVersionID: v2.ID,
		Version:           2,
		Passed:            true,
		OutputSample:      json.RawMessage(`{"ok":true}`),
		Summary:           "2/2 rules passed",
		TriggeredBy:       &owner.ID,
		Results: []domain.ContractRunResult{
			{RuleID: "r1", RuleKind: "exact", Evaluator: "exact", Passed: true, Message: "matched", Position: 0},
			{RuleID: "r2", RuleKind: "regex", Evaluator: "regex", Passed: true, Message: "matched", Position: 1},
		},
		Audit: domain.AuditEvent{ActorUserID: &owner.ID, Action: "contract.run.completed"},
	})
	if err != nil {
		t.Fatalf("create passing run: %v", err)
	}

	lastPass, err := store.GetLastPassingContractRun(ctx, c.ID)
	if err != nil || lastPass.ID != passRun.ID {
		t.Fatalf("last passing run = %+v err=%v", lastPass, err)
	}

	// Persist regressed failing run referencing passRun.
	failRun, err := store.CreateContractRun(ctx, CreateContractRunParams{
		ID:                 uuid.New(),
		ContractID:         c.ID,
		ContractVersionID:  v2.ID,
		Version:            2,
		Passed:             false,
		Regression:         true,
		RegressedFromRunID: &passRun.ID,
		OutputSample:       json.RawMessage(`{"ok":false}`),
		Summary:            "1/2 rules failed (regression detected)",
		TriggeredBy:        &owner.ID,
		Results: []domain.ContractRunResult{
			{RuleID: "r1", RuleKind: "exact", Evaluator: "exact", Passed: false, Message: "mismatch", Position: 0},
			{RuleID: "r2", RuleKind: "regex", Evaluator: "regex", Passed: true, Message: "matched", Position: 1},
		},
		Audit: domain.AuditEvent{ActorUserID: &owner.ID, Action: "contract.run.completed"},
	})
	if err != nil {
		t.Fatalf("create failing run: %v", err)
	}

	gotRun, err := store.GetContractRun(ctx, failRun.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if !gotRun.Regression || gotRun.RegressedFromRunID == nil || *gotRun.RegressedFromRunID != passRun.ID {
		t.Fatalf("regression not persisted: %+v", gotRun)
	}
	if len(gotRun.Results) != 2 || gotRun.Results[0].Passed || !gotRun.Results[1].Passed {
		t.Fatalf("unexpected run results: %+v", gotRun.Results)
	}

	// Delete cascades versions and runs.
	if err := store.DeleteContract(ctx, DeleteContractParams{
		ID:    c.ID,
		Audit: domain.AuditEvent{ActorUserID: &owner.ID, Action: "contract.deleted"},
	}); err != nil {
		t.Fatalf("delete contract: %v", err)
	}
	if _, err := store.GetContract(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}
