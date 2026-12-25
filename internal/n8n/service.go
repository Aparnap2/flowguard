package n8n

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/secret"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// Sentinel errors returned by the service.
var (
	ErrEncryptionUnavailable = errors.New("n8n: credential encryption is not configured (set FLOWGUARD_ENCRYPTION_KEY)")
	ErrInvalidInstanceURL    = errors.New("n8n: invalid instance URL")
	ErrInvalidAPIKey         = errors.New("n8n: invalid API key")
	ErrInvalidName           = errors.New("n8n: invalid instance name")
	ErrInstanceExists        = errors.New("n8n: an instance with this URL already exists")
	ErrSyncIncomplete        = errors.New("n8n: sync incomplete; instance has more data than one sync window")
)

// Store is the persistence surface the service needs. *storage.Store satisfies it.
type Store interface {
	CreateInstance(ctx context.Context, p storage.CreateInstanceParams) (domain.N8NInstance, error)
	ListInstances(ctx context.Context) ([]domain.N8NInstance, error)
	GetInstance(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error)
	FindInstanceByBaseURL(ctx context.Context, baseURL string) (domain.N8NInstance, error)
	UpdateInstanceStatus(ctx context.Context, id uuid.UUID, status domain.InstanceStatus, lastError string) error
	SyncInstance(ctx context.Context, p storage.SyncInstanceParams) error
	DeleteInstance(ctx context.Context, p storage.DeleteInstanceParams) error
	ListWorkflowsByInstance(ctx context.Context, instanceID uuid.UUID) ([]domain.N8NWorkflow, error)
	ListExecutionsByInstance(ctx context.Context, instanceID uuid.UUID) ([]domain.N8NExecution, error)
}

// APIClient is the public-API surface used for connection checks and polling.
// *Client satisfies it.
type APIClient interface {
	Ping(ctx context.Context) error
	ListWorkflows(ctx context.Context, p ListWorkflowsParams) (Page[Workflow], error)
	ListExecutions(ctx context.Context, p ListExecutionsParams) (Page[Execution], error)
}

// Actor identifies who performed an audited action.
type Actor struct {
	UserID    *uuid.UUID
	IP        string
	RequestID string
}

// Service owns instance registration, connection checks and discovery sync.
// The API key is decrypted in memory for one operation and never logged.
type Service struct {
	store     Store
	box       *secret.Box
	newClient func(baseURL, apiKey string) (APIClient, error)
	log       *slog.Logger
	now       func() time.Time

	pageSize      int
	maxPages      int
	initialWindow time.Duration
	overlap       time.Duration
}

// ServiceOption configures optional Service behaviour.
type ServiceOption func(*Service)

// WithClock overrides time for tests.
func WithClock(now func() time.Time) ServiceOption {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithClientFactory overrides API client construction for tests.
func WithClientFactory(factory func(baseURL, apiKey string) (APIClient, error)) ServiceOption {
	return func(s *Service) {
		if factory != nil {
			s.newClient = factory
		}
	}
}

// WithSyncLimits overrides the page and time-window limits for tests.
func WithSyncLimits(pageSize, maxPages int, initialWindow, overlap time.Duration) ServiceOption {
	return func(s *Service) {
		if pageSize > 0 {
			s.pageSize = pageSize
		}
		if maxPages > 0 {
			s.maxPages = maxPages
		}
		if initialWindow > 0 {
			s.initialWindow = initialWindow
		}
		if overlap >= 0 {
			s.overlap = overlap
		}
	}
}

// NewService builds the n8n integration service. A nil box means credential
// encryption is unavailable and instance registration returns
// ErrEncryptionUnavailable.
func NewService(store Store, box *secret.Box, log *slog.Logger, opts ...ServiceOption) (*Service, error) {
	if store == nil {
		return nil, errors.New("n8n: store is required")
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Service{
		store:         store,
		box:           box,
		log:           log,
		now:           time.Now,
		pageSize:      100,
		maxPages:      100,
		initialWindow: 24 * time.Hour,
		overlap:       10 * time.Minute,
	}
	s.newClient = func(baseURL, apiKey string) (APIClient, error) {
		return New(Config{BaseURL: baseURL, APIKey: apiKey})
	}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
}

// Register validates and stores a new n8n instance, sealing the API key with
// AES-256-GCM bound to the instance ID.
func (s *Service) Register(ctx context.Context, actor Actor, name, baseURL, apiKey string) (domain.N8NInstance, error) {
	if s.box == nil {
		return domain.N8NInstance{}, ErrEncryptionUnavailable
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return domain.N8NInstance{}, fmt.Errorf("%w: name must be 1-100 characters", ErrInvalidName)
	}
	normalized, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return domain.N8NInstance{}, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" || len(apiKey) > 4096 || strings.ContainsAny(apiKey, "\r\n") {
		return domain.N8NInstance{}, fmt.Errorf("%w: key must be 1-4096 characters on one line", ErrInvalidAPIKey)
	}

	if _, err := s.store.FindInstanceByBaseURL(ctx, normalized); err == nil {
		return domain.N8NInstance{}, ErrInstanceExists
	} else if !errors.Is(err, storage.ErrNotFound) {
		return domain.N8NInstance{}, err
	}

	id := uuid.New()
	sealed, err := s.box.Seal([]byte(apiKey), instanceAAD(id))
	if err != nil {
		return domain.N8NInstance{}, err
	}
	inst, err := s.store.CreateInstance(ctx, storage.CreateInstanceParams{
		ID:               id,
		Name:             name,
		BaseURL:          normalized,
		APIKeyCiphertext: sealed,
		Status:           domain.InstanceStatusPending,
		CreatedBy:        actor.UserID,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "n8n.instance.created",
			IP:          actor.IP,
			RequestID:   actor.RequestID,
			Metadata:    storage.MarshalMetadata(map[string]any{"name": name, "base_url": normalized}),
		},
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.N8NInstance{}, ErrInstanceExists
		}
		return domain.N8NInstance{}, err
	}
	s.log.InfoContext(ctx, "n8n instance registered", "instance_id", inst.ID, "base_url", normalized)
	return inst, nil
}

// List returns configured instances without their sealed credentials.
func (s *Service) List(ctx context.Context) ([]domain.N8NInstance, error) {
	return s.store.ListInstances(ctx)
}

// Get returns one instance by ID.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error) {
	return s.store.GetInstance(ctx, id)
}

// TestConnection calls the n8n public API with the stored key and records the
// outcome. It returns the updated instance.
func (s *Service) TestConnection(ctx context.Context, id uuid.UUID) (domain.N8NInstance, error) {
	inst, client, err := s.clientFor(ctx, id)
	if err != nil {
		return domain.N8NInstance{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var status domain.InstanceStatus
	var lastErr string
	if err := client.Ping(checkCtx); err != nil {
		status, lastErr = classify(err), SanitizeError(err)
		s.log.WarnContext(ctx, "n8n connection check failed", "instance_id", id, "status", status, "error", lastErr)
	} else {
		status = domain.InstanceStatusConnected
	}
	if err := s.store.UpdateInstanceStatus(ctx, id, status, lastErr); err != nil {
		return domain.N8NInstance{}, err
	}
	inst.Status = status
	inst.LastError = lastErr
	now := s.now()
	inst.LastCheckedAt = &now
	return inst, nil
}

// SyncResult summarises one discovery pass.
type SyncResult struct {
	Workflows  int
	Executions int
	WindowFrom time.Time
}

// Sync pulls workflow inventory and recent execution metadata into PostgreSQL.
func (s *Service) Sync(ctx context.Context, id uuid.UUID) (SyncResult, error) {
	inst, client, err := s.clientFor(ctx, id)
	if err != nil {
		return SyncResult{}, err
	}
	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	workflows, err := s.fetchWorkflows(syncCtx, client)
	if err != nil {
		s.recordFailure(ctx, id, err)
		return SyncResult{}, err
	}
	windowFrom := s.now().Add(-s.initialWindow)
	if inst.LastSyncedAt != nil {
		windowFrom = inst.LastSyncedAt.Add(-s.overlap)
	}
	executions, err := s.fetchExecutions(syncCtx, client, windowFrom)
	if err != nil {
		s.recordFailure(ctx, id, err)
		return SyncResult{}, err
	}
	if err := s.store.SyncInstance(ctx, storage.SyncInstanceParams{
		InstanceID: id,
		Workflows:  workflows,
		Executions: executions,
	}); err != nil {
		return SyncResult{}, err
	}
	if err := s.store.UpdateInstanceStatus(ctx, id, domain.InstanceStatusConnected, ""); err != nil {
		return SyncResult{}, err
	}
	s.log.InfoContext(ctx, "n8n sync complete", "instance_id", id, "workflows", len(workflows), "executions", len(executions))
	return SyncResult{Workflows: len(workflows), Executions: len(executions), WindowFrom: windowFrom}, nil
}

// Delete removes an instance and its discovered data.
func (s *Service) Delete(ctx context.Context, actor Actor, id uuid.UUID) error {
	inst, err := s.store.GetInstance(ctx, id)
	if err != nil {
		return err
	}
	return s.store.DeleteInstance(ctx, storage.DeleteInstanceParams{
		ID: id,
		Audit: domain.AuditEvent{
			ActorUserID: actor.UserID,
			Action:      "n8n.instance.deleted",
			IP:          actor.IP,
			RequestID:   actor.RequestID,
			Metadata:    storage.MarshalMetadata(map[string]any{"name": inst.Name, "base_url": inst.BaseURL}),
		},
	})
}

// View bundles an instance with its stored inventory for the detail page.
type View struct {
	Instance   domain.N8NInstance
	Workflows  []domain.N8NWorkflow
	Executions []domain.N8NExecution
}

// View loads an instance with its stored workflows and executions.
func (s *Service) View(ctx context.Context, id uuid.UUID) (View, error) {
	inst, err := s.store.GetInstance(ctx, id)
	if err != nil {
		return View{}, err
	}
	workflows, err := s.store.ListWorkflowsByInstance(ctx, id)
	if err != nil {
		return View{}, err
	}
	executions, err := s.store.ListExecutionsByInstance(ctx, id)
	if err != nil {
		return View{}, err
	}
	return View{Instance: inst, Workflows: workflows, Executions: executions}, nil
}

func (s *Service) clientFor(ctx context.Context, id uuid.UUID) (domain.N8NInstance, APIClient, error) {
	if s.box == nil {
		return domain.N8NInstance{}, nil, ErrEncryptionUnavailable
	}
	inst, err := s.store.GetInstance(ctx, id)
	if err != nil {
		return domain.N8NInstance{}, nil, err
	}
	plaintext, err := s.box.Open(inst.APIKeyCiphertext, instanceAAD(inst.ID))
	if err != nil {
		return domain.N8NInstance{}, nil, fmt.Errorf("n8n: decrypt API key for instance %s: %w", inst.ID, err)
	}
	client, err := s.newClient(inst.BaseURL, string(plaintext))
	if err != nil {
		return domain.N8NInstance{}, nil, err
	}
	return inst, client, nil
}

func (s *Service) fetchWorkflows(ctx context.Context, client APIClient) ([]domain.N8NWorkflow, error) {
	var out []domain.N8NWorkflow
	cursor := ""
	for page := 0; page < s.maxPages; page++ {
		resp, err := client.ListWorkflows(ctx, ListWorkflowsParams{Limit: s.pageSize, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, wf := range resp.Data {
			out = append(out, domain.N8NWorkflow{
				ExternalID:        string(wf.ID),
				Name:              wf.Name,
				Active:            wf.Active,
				ActiveVersionID:   idValue(wf.ActiveVersionID),
				VersionID:         idValue(wf.VersionID),
				TriggerCount:      wf.TriggerCount,
				IsArchived:        wf.IsArchived,
				ExternalCreatedAt: timeValue(wf.CreatedAt),
				ExternalUpdatedAt: timeValue(wf.UpdatedAt),
			})
		}
		if resp.NextCursor == "" {
			return out, nil
		}
		cursor = resp.NextCursor
	}
	return nil, fmt.Errorf("%w: workflows exceeded %d pages", ErrSyncIncomplete, s.maxPages)
}

func (s *Service) fetchExecutions(ctx context.Context, client APIClient, from time.Time) ([]domain.N8NExecution, error) {
	var out []domain.N8NExecution
	cursor := ""
	for page := 0; page < s.maxPages; page++ {
		resp, err := client.ListExecutions(ctx, ListExecutionsParams{
			Limit: s.pageSize, Cursor: cursor, StartedAfter: &from,
		})
		if err != nil {
			return nil, err
		}
		for _, ex := range resp.Data {
			out = append(out, domain.N8NExecution{
				ExternalID:         string(ex.ID),
				WorkflowExternalID: string(ex.WorkflowID),
				Status:             string(ex.Status),
				Mode:               ex.Mode,
				StartedAt:          timeValue(ex.StartedAt),
				StoppedAt:          timeValue(ex.StoppedAt),
				Finished:           ex.Finished,
				RetryOf:            idValue(ex.RetryOf),
				RetrySuccessID:     idValue(ex.RetrySuccessID),
				WorkflowVersionID:  idValue(ex.WorkflowVersionID),
			})
		}
		if resp.NextCursor == "" {
			return out, nil
		}
		cursor = resp.NextCursor
	}
	return nil, fmt.Errorf("%w: executions exceeded %d pages", ErrSyncIncomplete, s.maxPages)
}

func (s *Service) recordFailure(ctx context.Context, id uuid.UUID, cause error) {
	status := classify(cause)
	msg := SanitizeError(cause)
	if err := s.store.UpdateInstanceStatus(ctx, id, status, msg); err != nil {
		s.log.WarnContext(ctx, "record n8n failure status", "instance_id", id, "error", err)
	}
}

// classify maps client failures to an instance status.
func classify(err error) domain.InstanceStatus {
	switch {
	case err == nil:
		return domain.InstanceStatusConnected
	case errors.Is(err, ErrUnauthorized), errors.Is(err, ErrForbidden):
		return domain.InstanceStatusAuthFailed
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrBadRequest):
		return domain.InstanceStatusIncompatible
	case errors.Is(err, ErrBlockedAddress):
		return domain.InstanceStatusUnreachable
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == 401 || apiErr.StatusCode == 403:
			return domain.InstanceStatusAuthFailed
		case apiErr.StatusCode == 404:
			return domain.InstanceStatusIncompatible
		case apiErr.StatusCode >= 500:
			return domain.InstanceStatusUnreachable
		}
	}
	return domain.InstanceStatusUnreachable
}

// SanitizeError produces a bounded, single-line message safe to store and show.
// It never includes credentials because client errors never carry the API key.
func SanitizeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	return truncateUTF8(msg, 500)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

// NormalizeBaseURL validates an n8n base URL and canonicalises it.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: URL is required", ErrInvalidInstanceURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidInstanceURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: scheme must be http or https", ErrInvalidInstanceURL)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%w: host is required", ErrInvalidInstanceURL)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: URL must not contain credentials", ErrInvalidInstanceURL)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: URL must not contain a query or fragment", ErrInvalidInstanceURL)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

func instanceAAD(id uuid.UUID) []byte {
	return []byte("n8n_instance:" + id.String())
}

func idValue(id *ID) string {
	if id == nil {
		return ""
	}
	return string(*id)
}

func timeValue(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}
