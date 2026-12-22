package storage

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// CreateContractParams describes a new contract and its initial version.
type CreateContractParams struct {
	ID                 uuid.UUID
	VersionID          uuid.UUID
	Name               string
	Description        string
	WorkflowExternalID string
	Rules              json.RawMessage
	ContentHash        string
	CreatedBy          *uuid.UUID
	Audit              domain.AuditEvent
}

// CreateContract stores a contract, its v1 immutable version, and its audit
// event in one transaction.
func (s *Store) CreateContract(ctx context.Context, p CreateContractParams) (domain.Contract, domain.ContractVersion, error) {
	var contract domain.Contract
	var version domain.ContractVersion
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		cRow, err := q.CreateContract(ctx, sqlcgen.CreateContractParams{
			ID:                 p.ID,
			Name:               p.Name,
			Description:        p.Description,
			WorkflowExternalID: p.WorkflowExternalID,
			LatestVersion:      1,
			CreatedBy:          p.CreatedBy,
		})
		if err != nil {
			return err
		}
		vRow, err := q.CreateContractVersion(ctx, sqlcgen.CreateContractVersionParams{
			ID:          p.VersionID,
			ContractID:  cRow.ID,
			Version:     1,
			Rules:       p.Rules,
			ContentHash: p.ContentHash,
			CreatedBy:   p.CreatedBy,
		})
		if err != nil {
			return err
		}
		contract = contractFromRow(cRow)
		version = contractVersionFromRow(vRow)
		audit := p.Audit
		audit.TargetType = "contract"
		audit.TargetID = contract.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return contract, version, err
}

// UpdateContractParams describes a contract metadata update and a new immutable
// version of its rules.
type UpdateContractParams struct {
	ContractID         uuid.UUID
	VersionID          uuid.UUID
	Name               string
	Description        string
	WorkflowExternalID string
	Rules              json.RawMessage
	ContentHash        string
	UpdatedBy          *uuid.UUID
	Audit              domain.AuditEvent
}

// UpdateContract updates contract metadata, appends a new immutable version,
// and records an audit event in one transaction.
func (s *Store) UpdateContract(ctx context.Context, p UpdateContractParams) (domain.Contract, domain.ContractVersion, error) {
	var contract domain.Contract
	var version domain.ContractVersion
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		existing, err := q.GetContractForUpdate(ctx, p.ContractID)
		if err != nil {
			return mapErr(err)
		}
		nextVersion := existing.LatestVersion + 1
		cRow, err := q.UpdateContract(ctx, sqlcgen.UpdateContractParams{
			ID:                 p.ContractID,
			Name:               p.Name,
			Description:        p.Description,
			WorkflowExternalID: p.WorkflowExternalID,
			LatestVersion:      nextVersion,
		})
		if err != nil {
			return mapErr(err)
		}
		vRow, err := q.CreateContractVersion(ctx, sqlcgen.CreateContractVersionParams{
			ID:          p.VersionID,
			ContractID:  cRow.ID,
			Version:     nextVersion,
			Rules:       p.Rules,
			ContentHash: p.ContentHash,
			CreatedBy:   p.UpdatedBy,
		})
		if err != nil {
			return err
		}
		contract = contractFromRow(cRow)
		version = contractVersionFromRow(vRow)
		audit := p.Audit
		audit.TargetType = "contract"
		audit.TargetID = contract.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return contract, version, err
}

// DeleteContractParams describes a contract deletion.
type DeleteContractParams struct {
	ID    uuid.UUID
	Audit domain.AuditEvent
}

// DeleteContract removes a contract (versions and runs cascade) and records an
// audit event in the same transaction.
func (s *Store) DeleteContract(ctx context.Context, p DeleteContractParams) error {
	return s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.GetContract(ctx, p.ID); err != nil {
			return mapErr(err)
		}
		if err := q.DeleteContract(ctx, p.ID); err != nil {
			return err
		}
		audit := p.Audit
		audit.TargetType = "contract"
		audit.TargetID = p.ID.String()
		return insertAudit(ctx, q, audit)
	})
}

// GetContract loads one contract by ID.
func (s *Store) GetContract(ctx context.Context, id uuid.UUID) (domain.Contract, error) {
	row, err := s.q.GetContract(ctx, id)
	if err != nil {
		return domain.Contract{}, mapErr(err)
	}
	return contractFromRow(row), nil
}

// ListContracts returns all contracts ordered by most recently updated.
func (s *Store) ListContracts(ctx context.Context) ([]domain.Contract, error) {
	rows, err := s.q.ListContracts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Contract, 0, len(rows))
	for _, row := range rows {
		out = append(out, contractFromRow(row))
	}
	return out, nil
}

// GetLatestContractVersion loads the newest version of a contract.
func (s *Store) GetLatestContractVersion(ctx context.Context, contractID uuid.UUID) (domain.ContractVersion, error) {
	row, err := s.q.GetLatestContractVersion(ctx, contractID)
	if err != nil {
		return domain.ContractVersion{}, mapErr(err)
	}
	return contractVersionFromRow(row), nil
}

// GetContractVersion loads a specific contract version by ID.
func (s *Store) GetContractVersion(ctx context.Context, id uuid.UUID) (domain.ContractVersion, error) {
	row, err := s.q.GetContractVersion(ctx, id)
	if err != nil {
		return domain.ContractVersion{}, mapErr(err)
	}
	return contractVersionFromRow(row), nil
}

// ListContractVersions returns all versions for a contract, newest first.
func (s *Store) ListContractVersions(ctx context.Context, contractID uuid.UUID) ([]domain.ContractVersion, error) {
	rows, err := s.q.ListContractVersions(ctx, contractID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ContractVersion, 0, len(rows))
	for _, row := range rows {
		out = append(out, contractVersionFromRow(row))
	}
	return out, nil
}

// CreateContractRunParams describes a completed contract evaluation run and its
// per-rule results.
type CreateContractRunParams struct {
	ID                 uuid.UUID
	ContractID         uuid.UUID
	ContractVersionID  uuid.UUID
	Version            int
	Passed             bool
	Regression         bool
	RegressedFromRunID *uuid.UUID
	InputSample        json.RawMessage
	OutputSample       json.RawMessage
	Summary            string
	TriggeredBy        *uuid.UUID
	Results            []domain.ContractRunResult
	Audit              domain.AuditEvent
}

// CreateContractRun persists a run, all its per-rule results, and its audit
// event in one transaction.
func (s *Store) CreateContractRun(ctx context.Context, p CreateContractRunParams) (domain.ContractRun, error) {
	var run domain.ContractRun
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		inputSample := p.InputSample
		if len(inputSample) == 0 {
			inputSample = json.RawMessage("null")
		}
		rRow, err := q.CreateContractRun(ctx, sqlcgen.CreateContractRunParams{
			ID:                 p.ID,
			ContractID:         p.ContractID,
			ContractVersionID:  p.ContractVersionID,
			Passed:             p.Passed,
			Regression:         p.Regression,
			RegressedFromRunID: p.RegressedFromRunID,
			InputSample:        inputSample,
			OutputSample:       p.OutputSample,
			Summary:            p.Summary,
			TriggeredBy:        p.TriggeredBy,
		})
		if err != nil {
			return err
		}
		results := make([]domain.ContractRunResult, 0, len(p.Results))
		for idx, res := range p.Results {
			resID := res.ID
			if resID == uuid.Nil {
				resID = uuid.New()
			}
			details := res.Details
			if len(details) == 0 {
				details = json.RawMessage("{}")
			}
			pos := res.Position
			if pos == 0 {
				pos = idx
			}
			resRow, err := q.CreateContractRunResult(ctx, sqlcgen.CreateContractRunResultParams{
				ID:        resID,
				RunID:     rRow.ID,
				RuleID:    res.RuleID,
				RuleKind:  res.RuleKind,
				Evaluator: res.Evaluator,
				Passed:    res.Passed,
				Message:   res.Message,
				Details:   details,
				Position:  int32(pos),
			})
			if err != nil {
				return err
			}
			results = append(results, contractRunResultFromRow(resRow))
		}
		run = domain.ContractRun{
			ID:                 rRow.ID,
			ContractID:         rRow.ContractID,
			ContractVersionID:  rRow.ContractVersionID,
			Version:            p.Version,
			Passed:             rRow.Passed,
			Regression:         rRow.Regression,
			RegressedFromRunID: rRow.RegressedFromRunID,
			InputSample:        json.RawMessage(rRow.InputSample),
			OutputSample:       json.RawMessage(rRow.OutputSample),
			Summary:            rRow.Summary,
			TriggeredBy:        rRow.TriggeredBy,
			CreatedAt:          rRow.CreatedAt.Time,
			Results:            results,
		}
		audit := p.Audit
		audit.TargetType = "contract_run"
		audit.TargetID = run.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return run, err
}

// GetContractRun loads one contract run with its per-rule results.
func (s *Store) GetContractRun(ctx context.Context, id uuid.UUID) (domain.ContractRun, error) {
	row, err := s.q.GetContractRun(ctx, id)
	if err != nil {
		return domain.ContractRun{}, mapErr(err)
	}
	resRows, err := s.q.ListContractRunResults(ctx, id)
	if err != nil {
		return domain.ContractRun{}, err
	}
	results := make([]domain.ContractRunResult, 0, len(resRows))
	for _, r := range resRows {
		results = append(results, contractRunResultFromRow(r))
	}
	return domain.ContractRun{
		ID:                 row.ID,
		ContractID:         row.ContractID,
		ContractVersionID:  row.ContractVersionID,
		Version:            int(row.ContractVersion),
		Passed:             row.Passed,
		Regression:         row.Regression,
		RegressedFromRunID: row.RegressedFromRunID,
		InputSample:        json.RawMessage(row.InputSample),
		OutputSample:       json.RawMessage(row.OutputSample),
		Summary:            row.Summary,
		TriggeredBy:        row.TriggeredBy,
		CreatedAt:          row.CreatedAt.Time,
		Results:            results,
	}, nil
}

// ListContractRuns returns recent runs for a contract, newest first.
func (s *Store) ListContractRuns(ctx context.Context, contractID uuid.UUID, limit int) ([]domain.ContractRun, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.q.ListContractRunsByContract(ctx, sqlcgen.ListContractRunsByContractParams{
		ContractID: contractID,
		Limit:      int32(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ContractRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.ContractRun{
			ID:                 row.ID,
			ContractID:         row.ContractID,
			ContractVersionID:  row.ContractVersionID,
			Version:            int(row.ContractVersion),
			Passed:             row.Passed,
			Regression:         row.Regression,
			RegressedFromRunID: row.RegressedFromRunID,
			InputSample:        json.RawMessage(row.InputSample),
			OutputSample:       json.RawMessage(row.OutputSample),
			Summary:            row.Summary,
			TriggeredBy:        row.TriggeredBy,
			CreatedAt:          row.CreatedAt.Time,
		})
	}
	return out, nil
}

// GetLastPassingContractRun returns the most recent passing run for a specific
// contract version, or ErrNotFound if no passing run exists for that version.
// Scoping to versionID ensures contract edits never produce misleading
// regressions against a different rule set.
func (s *Store) GetLastPassingContractRun(ctx context.Context, contractID, versionID uuid.UUID) (domain.ContractRun, error) {
	row, err := s.q.GetLastPassingContractRun(ctx, sqlcgen.GetLastPassingContractRunParams{
		ContractID:        contractID,
		ContractVersionID: versionID,
	})
	if err != nil {
		return domain.ContractRun{}, mapErr(err)
	}
	return domain.ContractRun{
		ID:                 row.ID,
		ContractID:         row.ContractID,
		ContractVersionID:  row.ContractVersionID,
		Version:            int(row.ContractVersion),
		Passed:             row.Passed,
		Regression:         row.Regression,
		RegressedFromRunID: row.RegressedFromRunID,
		InputSample:        json.RawMessage(row.InputSample),
		OutputSample:       json.RawMessage(row.OutputSample),
		Summary:            row.Summary,
		TriggeredBy:        row.TriggeredBy,
		CreatedAt:          row.CreatedAt.Time,
	}, nil
}

func contractFromRow(r sqlcgen.Contract) domain.Contract {
	return domain.Contract{
		ID:                 r.ID,
		Name:               r.Name,
		Description:        r.Description,
		WorkflowExternalID: r.WorkflowExternalID,
		LatestVersion:      int(r.LatestVersion),
		CreatedBy:          r.CreatedBy,
		CreatedAt:          r.CreatedAt.Time,
		UpdatedAt:          r.UpdatedAt.Time,
	}
}

func contractVersionFromRow(r sqlcgen.ContractVersion) domain.ContractVersion {
	return domain.ContractVersion{
		ID:          r.ID,
		ContractID:  r.ContractID,
		Version:     int(r.Version),
		Rules:       json.RawMessage(r.Rules),
		ContentHash: r.ContentHash,
		CreatedBy:   r.CreatedBy,
		CreatedAt:   r.CreatedAt.Time,
	}
}

func contractRunResultFromRow(r sqlcgen.ContractRunResult) domain.ContractRunResult {
	return domain.ContractRunResult{
		ID:        r.ID,
		RunID:     r.RunID,
		RuleID:    r.RuleID,
		RuleKind:  r.RuleKind,
		Evaluator: r.Evaluator,
		Passed:    r.Passed,
		Message:   r.Message,
		Details:   json.RawMessage(r.Details),
		Position:  int(r.Position),
	}
}
