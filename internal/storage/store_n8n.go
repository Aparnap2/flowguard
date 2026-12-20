package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// CreateInstanceParams describes a newly registered n8n instance.
type CreateInstanceParams struct {
	ID               uuid.UUID
	Name             string
	BaseURL          string
	APIKeyCiphertext []byte
	Status           domain.InstanceStatus
	CreatedBy        *uuid.UUID
	Audit            domain.AuditEvent
}

// CreateInstance stores an instance and its audit event atomically.
func (s *Store) CreateInstance(ctx context.Context, p CreateInstanceParams) (domain.N8NInstance, error) {
	var out domain.N8NInstance
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.CreateInstance(ctx, sqlcgen.CreateInstanceParams{
			ID:               p.ID,
			Name:             p.Name,
			BaseUrl:          p.BaseURL,
			ApiKeyCiphertext: p.APIKeyCiphertext,
			Status:           string(p.Status),
			CreatedBy:        p.CreatedBy,
		})
		if err != nil {
			return err
		}
		out = instanceFromRow(row)
		audit := p.Audit
		audit.TargetType = "n8n_instance"
		audit.TargetID = out.ID.String()
		return insertAudit(ctx, q, audit)
	})
	return out, err
}

// ListInstances returns all configured n8n instances in creation order.
func (s *Store) ListInstances(ctx context.Context) ([]domain.N8NInstance, error) {
	rows, err := s.q.ListInstances(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.N8NInstance, 0, len(rows))
	for _, row := range rows {
		out = append(out, instanceFromRow(row))
	}
	return out, nil
}

// GetInstance loads one instance by id.
func (s *Store) GetInstance(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error) {
	row, err := s.q.GetInstance(ctx, id)
	if err != nil {
		return domain.N8NInstance{}, mapErr(err)
	}
	return instanceFromRow(row), nil
}

// FindInstanceByBaseURL loads one instance by its normalized base URL.
func (s *Store) FindInstanceByBaseURL(ctx context.Context, baseURL string) (domain.N8NInstance, error) {
	row, err := s.q.GetInstanceByBaseURL(ctx, baseURL)
	if err != nil {
		return domain.N8NInstance{}, mapErr(err)
	}
	return instanceFromRow(row), nil
}

// UpdateInstanceStatus records the latest connection check outcome.
func (s *Store) UpdateInstanceStatus(ctx context.Context, id uuid.UUID, status domain.InstanceStatus, lastError string) error {
	if !status.Valid() {
		return fmt.Errorf("invalid instance status %q", status)
	}
	if len(lastError) > 1000 {
		lastError = lastError[:1000]
	}
	return s.q.UpdateInstanceStatus(ctx, sqlcgen.UpdateInstanceStatusParams{
		ID: id, Status: string(status), LastError: lastError,
	})
}

// DeleteInstanceParams describes an instance removal.
type DeleteInstanceParams struct {
	ID    uuid.UUID
	Audit domain.AuditEvent
}

// DeleteInstance removes an instance (workflows and executions cascade) and
// records the audit event in the same transaction.
func (s *Store) DeleteInstance(ctx context.Context, p DeleteInstanceParams) error {
	return s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.DeleteInstance(ctx, p.ID); err != nil {
			return err
		}
		audit := p.Audit
		audit.TargetType = "n8n_instance"
		audit.TargetID = p.ID.String()
		return insertAudit(ctx, q, audit)
	})
}

// SyncInstanceParams is one discovery snapshot for an instance.
type SyncInstanceParams struct {
	InstanceID uuid.UUID
	Workflows  []domain.N8NWorkflow
	Executions []domain.N8NExecution
}

// SyncInstance upserts the workflows and executions observed in one discovery
// pass and marks workflows missing from the snapshot as absent. All writes are
// one transaction so a partial failure never leaves half a snapshot.
func (s *Store) SyncInstance(ctx context.Context, p SyncInstanceParams) error {
	return s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.MarkWorkflowsAbsent(ctx, p.InstanceID); err != nil {
			return err
		}
		for _, wf := range p.Workflows {
			if err := q.UpsertWorkflow(ctx, sqlcgen.UpsertWorkflowParams{
				InstanceID:        p.InstanceID,
				ExternalID:        wf.ExternalID,
				Name:              wf.Name,
				Active:            wf.Active,
				ActiveVersionID:   nullableString(wf.ActiveVersionID),
				VersionID:         nullableString(wf.VersionID),
				TriggerCount:      int32(wf.TriggerCount), //nolint:gosec // n8n trigger counts are small
				IsArchived:        wf.IsArchived,
				IsPresent:         true,
				ExternalCreatedAt: nullableTime(wf.ExternalCreatedAt),
				ExternalUpdatedAt: nullableTime(wf.ExternalUpdatedAt),
			}); err != nil {
				return err
			}
		}
		for _, ex := range p.Executions {
			if err := q.UpsertExecution(ctx, sqlcgen.UpsertExecutionParams{
				InstanceID:         p.InstanceID,
				ExternalID:         ex.ExternalID,
				WorkflowExternalID: ex.WorkflowExternalID,
				Status:             ex.Status,
				Mode:               ex.Mode,
				StartedAt:          nullableTime(ex.StartedAt),
				StoppedAt:          nullableTime(ex.StoppedAt),
				Finished:           ex.Finished,
				RetryOf:            nullableString(ex.RetryOf),
				RetrySuccessID:     nullableString(ex.RetrySuccessID),
				WorkflowVersionID:  nullableString(ex.WorkflowVersionID),
			}); err != nil {
				return err
			}
		}
		return q.TouchInstanceSync(ctx, p.InstanceID)
	})
}

// ListWorkflowsByInstance returns the stored workflow inventory.
func (s *Store) ListWorkflowsByInstance(ctx context.Context, instanceID uuid.UUID) ([]domain.N8NWorkflow, error) {
	rows, err := s.q.ListWorkflowsByInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.N8NWorkflow, 0, len(rows))
	for _, row := range rows {
		out = append(out, workflowFromRow(row))
	}
	return out, nil
}

// ListExecutionsByInstance returns stored execution metadata ordered by row.
func (s *Store) ListExecutionsByInstance(ctx context.Context, instanceID uuid.UUID) ([]domain.N8NExecution, error) {
	rows, err := s.q.ListExecutionsByInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	return executionsFromRows(rows), nil
}

// ListNonTerminalExecutions returns executions still in new/running/waiting.
func (s *Store) ListNonTerminalExecutions(ctx context.Context, instanceID uuid.UUID) ([]domain.N8NExecution, error) {
	rows, err := s.q.ListNonTerminalExecutions(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	return executionsFromRows(rows), nil
}

func executionsFromRows(rows []sqlcgen.N8nExecution) []domain.N8NExecution {
	out := make([]domain.N8NExecution, 0, len(rows))
	for _, row := range rows {
		out = append(out, executionFromRow(row))
	}
	return out
}

func instanceFromRow(row sqlcgen.N8nInstance) domain.N8NInstance {
	out := domain.N8NInstance{
		ID:               row.ID,
		Name:             row.Name,
		BaseURL:          row.BaseUrl,
		APIKeyCiphertext: row.ApiKeyCiphertext,
		Status:           domain.InstanceStatus(row.Status),
		LastError:        row.LastError,
		CreatedBy:        row.CreatedBy,
		CreatedAt:        row.CreatedAt.Time,
		UpdatedAt:        row.UpdatedAt.Time,
	}
	if row.LastCheckedAt.Valid {
		t := row.LastCheckedAt.Time
		out.LastCheckedAt = &t
	}
	if row.LastSyncedAt.Valid {
		t := row.LastSyncedAt.Time
		out.LastSyncedAt = &t
	}
	return out
}

func workflowFromRow(row sqlcgen.N8nWorkflow) domain.N8NWorkflow {
	out := domain.N8NWorkflow{
		ID:           row.ID,
		InstanceID:   row.InstanceID,
		ExternalID:   row.ExternalID,
		Name:         row.Name,
		Active:       row.Active,
		TriggerCount: int(row.TriggerCount),
		IsArchived:   row.IsArchived,
		IsPresent:    row.IsPresent,
		FirstSeenAt:  row.FirstSeenAt.Time,
		LastSeenAt:   row.LastSeenAt.Time,
	}
	if row.ActiveVersionID != nil {
		out.ActiveVersionID = *row.ActiveVersionID
	}
	if row.VersionID != nil {
		out.VersionID = *row.VersionID
	}
	if row.ExternalCreatedAt.Valid {
		out.ExternalCreatedAt = row.ExternalCreatedAt.Time
	}
	if row.ExternalUpdatedAt.Valid {
		out.ExternalUpdatedAt = row.ExternalUpdatedAt.Time
	}
	return out
}

func executionFromRow(row sqlcgen.N8nExecution) domain.N8NExecution {
	out := domain.N8NExecution{
		ID:                 row.ID,
		InstanceID:         row.InstanceID,
		ExternalID:         row.ExternalID,
		WorkflowExternalID: row.WorkflowExternalID,
		Status:             row.Status,
		Mode:               row.Mode,
		Finished:           row.Finished,
		FirstSeenAt:        row.FirstSeenAt.Time,
		LastSeenAt:         row.LastSeenAt.Time,
	}
	if row.StartedAt.Valid {
		out.StartedAt = row.StartedAt.Time
	}
	if row.StoppedAt.Valid {
		out.StoppedAt = row.StoppedAt.Time
	}
	if row.RetryOf != nil {
		out.RetryOf = *row.RetryOf
	}
	if row.RetrySuccessID != nil {
		out.RetrySuccessID = *row.RetrySuccessID
	}
	if row.WorkflowVersionID != nil {
		out.WorkflowVersionID = *row.WorkflowVersionID
	}
	return out
}

func nullableString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func nullableTime(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}
