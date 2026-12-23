// Package webui contains the server-rendered templ components for FlowGuard.
package webui

import (
	"time"

	"github.com/Aparnap2/flowguard/internal/domain"
)

// BaseData is shared by every rendered page.
type BaseData struct {
	Title          string
	Active         string
	Version        string
	Env            string
	Flash          string
	Error          string
	CSRF           string
	User           *domain.User
	CanManageUsers bool
}

// LoginData backs the sign-in page.
type LoginData struct {
	BaseData
	Next  string
	Email string
}

// DashboardData backs the overview page.
type DashboardData struct {
	BaseData
	Status          StatusView
	Audit           []AuditRow
	UserCount       int
	EventStats      *EventStatsView
	OpenDiscrepancy int
	HasConsoleStats bool
}

// EventStatsView summarizes durable event inbox counts.
type EventStatsView struct {
	Received      int64
	Processing    int64
	RetryWait     int64
	Processed     int64
	DeadLetter    int64
	OldestPending string
	LastProcessed string
}

// EventsData backs the Event Inbox page.
type EventsData struct {
	BaseData
	Stats        EventStatsView
	Events       []EventRow
	StatusFilter string
	CanReprocess bool
}

// EventRow is a display projection of an InboundEvent.
type EventRow struct {
	ID            string
	Source        string
	InstanceID    string
	SourceEventID string
	EventType     string
	WorkflowID    string
	ExecutionID   string
	Status        string
	StatusClass   string
	Attempts      int
	MaxAttempts   int
	NextAttemptAt string
	LastError     string
	ReceivedAt    string
	CanReprocess  bool
}

// OperationsData backs the Business Operations Explorer list page.
type OperationsData struct {
	BaseData
	Operations  []OperationListRow
	StateFilter string
	Query       string
}

// OperationListRow is a display projection of a BusinessOperation.
type OperationListRow struct {
	ID             string
	OperationType  string
	BusinessKey    string
	State          string
	StateClass     string
	Version        int
	OutcomeSummary string
	UpdatedAt      string
}

// OperationDetailData backs the full traceable BusinessOperation detail page.
type OperationDetailData struct {
	BaseData
	Operation   OperationListRow
	Events      []OperationEventRow
	Checkpoints []OperationCheckpointRow
	Effects     []ExternalEffectRow
	Consistency []ConsistencyRunRow
	Discrepancy []DiscrepancyRow
	Transitions []OperationTransitionRow
}

// OperationEventRow is a correlated event/execution row.
type OperationEventRow struct {
	EventID     string
	WorkflowID  string
	ExecutionID string
	LinkedAt    string
}

// OperationCheckpointRow is a checkpoint row.
type OperationCheckpointRow struct {
	Name         string
	Status       string
	StatusClass  string
	ExternalRef  string
	ReplaySafety string
	Evidence     string
	VerifiedAt   string
}

// ExternalEffectRow is a display projection of an M8 ExternalEffect.
type ExternalEffectRow struct {
	ID             string
	CheckpointName string
	Provider       string
	EffectType     string
	IdempotencyKey string
	ExternalRef    string
	Status         string
	StatusClass    string
	LastVerifiedAt string
}

// ConsistencyRunRow is a display projection of an M9 ConsistencyRun.
type ConsistencyRunRow struct {
	ID               string
	Status           string
	StatusClass      string
	EvaluatorVersion string
	TotalEffects     int
	ConfirmedCount   int
	DiscrepancyCount int
	UnknownCount     int
	Summary          string
	EvaluatedAt      string
}

// ConsistencyData backs the Consistency Center page.
type ConsistencyData struct {
	BaseData
	Discrepancies []DiscrepancyRow
}

// DiscrepancyRow is a display projection of a fingerprinted discrepancy.
type DiscrepancyRow struct {
	ID               string
	OperationID      string
	Provider         string
	Category         string
	Severity         string
	SeverityClass    string
	ExpectedSummary  string
	ObservedSummary  string
	EvidenceRefs     string
	ResolutionStatus string
	FirstDetectedAt  string
	LastDetectedAt   string
}

// OperationTransitionRow is an append-only state transition row with real
// waterfall timing computed strictly from persisted timestamps.
type OperationTransitionRow struct {
	FromState     string
	ToState       string
	StateClass    string
	Reason        string
	Actor         string
	OccurredAt    string
	DurationLabel string
	OffsetPct     int
	WidthPct      int
}

// ProcessExplorerData backs the linear-band Process Explorer page.
type ProcessExplorerData struct {
	BaseData
	OperationType   string
	Mode            string // "frequency" or "latency"
	AvailableTypes  []string
	TotalOps        int64
	VerifiedOps     int64
	VerifiedYield   string
	AvgCycleLabel   string
	ReworkHits      int64
	TotalEdges      int
	BottleneckLabel string
	BottleneckTime  string
	BottleneckHref  string
	StageBands      []ProcessStageBand
	TransitionTable []ProcessEdgeRow
	Deviations      []ProcessEdgeRow
	ReworkRows      []ProcessEdgeRow
}

// ProcessStageBand renders one horizontal linear lifecycle band.
type ProcessStageBand struct {
	State          string
	StateClass     string
	BarClass       string
	WidthClass     string
	OperationCount int64
	EntryCount     int64
	ReworkCount    int64
	SharePct       string
	Href           string
}

// ProcessEdgeRow backs the clickable linear-band transition table and inspector.
type ProcessEdgeRow struct {
	FromState       string
	ToState         string
	StateClass      string
	BarClass        string
	WidthClass      string
	TransitionCount int64
	OperationCount  int64
	AvgDuration     string
	P95Duration     string
	MaxDuration     string
	IsRework        bool
	IsException     bool
	SharePct        string
	Href            string
}

// StatusView is the health snapshot rendered by the status partial.
type StatusView struct {
	Healthy   bool
	LatencyMS float64
	Uptime    string
	Version   string
	CheckedAt time.Time
}

// AuditRow is a display projection of an audit event.
type AuditRow struct {
	Time   string
	Action string
	Actor  string
	Target string
	IP     string
}

// UsersData backs the user administration page.
type UsersData struct {
	BaseData
	Users   []UserRow
	IsOwner bool
}

// UserRow is a display projection of an account.
type UserRow struct {
	ID          string
	Email       string
	DisplayName string
	Role        string
	Active      bool
	LastLogin   string
	IsSelf      bool
}

// SettingsData backs the settings page.
type SettingsData struct {
	BaseData
	SessionStarted   string
	SessionExpires   string
	SessionUserAgent string
}

// ErrorData backs the error page.
type ErrorData struct {
	BaseData
	Code    int
	Message string
}

// InstancesData backs the n8n instances page.
type InstancesData struct {
	BaseData
	Instances       []InstanceRow
	CanManage       bool
	EncryptionReady bool
}

// InstanceRow is a display projection of a connected n8n instance.
type InstanceRow struct {
	ID             string
	Name           string
	BaseURL        string
	Status         string
	StatusClass    string
	StatusLabel    string
	LastChecked    string
	LastSynced     string
	LastError      string
	WorkflowCount  int
	ExecutionCount int
}

// InstanceDetailData backs the instance detail page.
type InstanceDetailData struct {
	BaseData
	Instance   InstanceRow
	Workflows  []WorkflowRow
	Executions []ExecutionRow
	CanManage  bool
}

// ContractsData backs the contracts list and creation page.
type ContractsData struct {
	BaseData
	Contracts []ContractRow
	CanWrite  bool
	FormName  string
	FormDesc  string
	FormWfID  string
	FormRules string
}

// ContractRow is a display projection of a Workflow Contract.
type ContractRow struct {
	ID            string
	Name          string
	Description   string
	WorkflowID    string
	LatestVersion int
	UpdatedAt     string
	LastRunID     string
	LastRunLabel  string
	LastRunClass  string
	HasRegression bool
}

// ContractDetailData backs the contract editor, test runner, and run history page.
type ContractDetailData struct {
	BaseData
	Contract   ContractRow
	CanWrite   bool
	RulesJSON  string
	FormName   string
	FormDesc   string
	FormWfID   string
	FormRules  string
	FormInput  string
	FormOutput string
	Versions   []ContractVersionRow
	Runs       []ContractRunRow
}

// ContractVersionRow is a display projection of an immutable contract version.
type ContractVersionRow struct {
	Version     int
	ContentHash string
	CreatedAt   string
}

// ContractRunRow is a display projection of a contract evaluation run.
type ContractRunRow struct {
	ID                 string
	ContractID         string
	Version            int
	Passed             bool
	Regression         bool
	RegressedFromRunID string
	StatusLabel        string
	StatusClass        string
	Summary            string
	CreatedAt          string
}

// ContractRunDetailData backs the contract run results page.
type ContractRunDetailData struct {
	BaseData
	Contract     ContractRow
	Run          ContractRunRow
	Results      []ContractRuleResultRow
	InputSample  string
	OutputSample string
}

// ContractRuleResultRow is a display projection of one evaluated rule.
type ContractRuleResultRow struct {
	RuleID      string
	RuleKind    string
	Evaluator   string
	Passed      bool
	StatusLabel string
	StatusClass string
	Message     string
	Details     string
}

// WorkflowRow is a discovered n8n workflow.
type WorkflowRow struct {
	ExternalID string
	Name       string
	Active     bool
	Present    bool
	Version    string
	Updated    string
}

// ExecutionRow is stored n8n execution metadata.
type ExecutionRow struct {
	ID          string
	WorkflowID  string
	Status      string
	StatusClass string
	Mode        string
	Started     string
	Stopped     string
	Finished    bool
}

func shortIDText(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// RecoveryQueueData backs the Recovery Center queue page.
type RecoveryQueueData struct {
	BaseData
	Items         []RecoveryQueueRow
	StateOptions  []RecoveryStateOption
	SelectedState string
	CanManage     bool
}

// RecoveryStateOption is one state filter choice.
type RecoveryStateOption struct {
	Value    string
	Label    string
	Selected bool
}

// RecoveryQueueRow is a bounded display projection of an operation in the queue.
type RecoveryQueueRow struct {
	OperationID                string
	OperationType              string
	BusinessKey                string
	State                      string
	StateClass                 string
	Version                    int
	CheckpointSummary          string
	CheckpointClass            string
	LatestPlanLabel            string
	LatestPlanClass            string
	LatestPlanDetail           string
	LatestAttemptLabel         string
	LatestAttemptClass         string
	LatestAttemptDetail        string
	LatestReconciliationLabel  string
	LatestReconciliationClass  string
	LatestReconciliationDetail string
	UpdatedAt                  string
}

// RecoveryDetailData backs the operation recovery detail and action page.
type RecoveryDetailData struct {
	BaseData
	CanManage       bool
	Operation       RecoveryOperationView
	Classification  RecoveryClassificationView
	Preview         *RecoveryClassificationView
	Checkpoints     []RecoveryCheckpointRow
	Plans           []RecoveryPlanRow
	Attempts        []RecoveryAttemptRow
	Reconciliations []RecoveryReconciliationRow
	Transitions     []RecoveryTransitionRow
}

// RecoveryOperationView is the operation header shown in the Recovery Center.
type RecoveryOperationView struct {
	ID             string
	OperationType  string
	BusinessKey    string
	State          string
	StateClass     string
	Version        int
	OutcomeSummary string
	CorrelationID  string
	OpenedAt       string
	ClosedAt       string
	UpdatedAt      string
	CanReconcile   bool
}

// RecoveryClassificationView is the deterministic planner output.
type RecoveryClassificationView struct {
	Available              bool
	Error                  string
	Safety                 string
	SafetyClass            string
	Action                 string
	ActionClass            string
	Reason                 string
	Guidance               string
	EvidenceRefs           []string
	LastVerifiedCheckpoint string
	PendingCheckpoints     []string
}

// RecoveryCheckpointRow is a bounded display projection of a checkpoint.
type RecoveryCheckpointRow struct {
	Name         string
	Status       string
	StatusClass  string
	ReplaySafety string
	ReplayClass  string
	ExternalRef  string
	Evidence     string
	VerifiedAt   string
	UpdatedAt    string
}

// RecoveryPlanRow is a display projection of an immutable recovery plan.
type RecoveryPlanRow struct {
	ID                     string
	Version                int
	OperationVersion       int
	Status                 string
	StatusClass            string
	Safety                 string
	SafetyClass            string
	Action                 string
	ActionClass            string
	DecisionReason         string
	PolicyVersion          string
	ContentHash            string
	LastVerifiedCheckpoint string
	PendingCheckpoints     string
	EvidenceRefs           string
	CreatedAt              string
	ExpiresAt              string
	ApprovedBy             string
	ApprovedAt             string
	CanApprove             bool
	CanExecute             bool
	ExecuteRequiresKey     bool
}

// RecoveryAttemptRow is a display projection of a recovery attempt.
type RecoveryAttemptRow struct {
	ID                     string
	PlanID                 string
	RequestKey             string
	SourceOperationVersion int
	PolicyVersion          string
	Safety                 string
	SafetyClass            string
	Action                 string
	ActionClass            string
	Status                 string
	StatusClass            string
	ErrorClass             string
	DecisionReason         string
	EvidenceRefs           string
	Initiator              string
	CorrelationID          string
	StartedAt              string
	CompletedAt            string
}

// RecoveryReconciliationRow is a bounded projection of a reconciliation attempt.
type RecoveryReconciliationRow struct {
	ID           string
	Strategy     string
	Status       string
	StatusClass  string
	Outcome      string
	OutcomeClass string
	Attempt      int
	Detail       string
	Expected     string
	Observed     string
	StartedAt    string
	CompletedAt  string
}

// RecoveryTransitionRow is a display projection of an operation transition.
type RecoveryTransitionRow struct {
	FromState  string
	ToState    string
	Reason     string
	Actor      string
	OccurredAt string
}

// CompensationsData backs the M10 /compensations page.
type CompensationsData struct {
	BaseData
	Contracts []CompensationContractRow
	Plans     []CompensationPlanRow
}

// CompensationContractRow renders one versioned compensation contract.
type CompensationContractRow struct {
	Provider         string
	EffectType       string
	Version          int
	ActionName       string
	Reversible       bool
	RequiresApproval bool
}

// CompensationPlanRow renders one compensation plan tied to an operation.
type CompensationPlanRow struct {
	ID              string
	OperationID     string
	OperationHref   string
	ContractVersion int
	IdempotencyKey  string
	Status          string
	StatusClass     string
	ExpiresAt       string
	Reason          string
}

// DriftData backs the M11 /drift page.
type DriftData struct {
	BaseData
	Findings []DriftFindingRow
	CanScan  bool
	Flash    string
}

// DriftFindingRow renders one deduplicated drift finding.
type DriftFindingRow struct {
	Kind          string
	Severity      string
	SeverityClass string
	ScopeType     string
	ScopeID       string
	ScopeHref     string
	Summary       string
	Threshold     string
	Observed      string
	LastDetected  string
}
