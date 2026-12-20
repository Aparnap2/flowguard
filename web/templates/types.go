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
	Status    StatusView
	Audit     []AuditRow
	UserCount int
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

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
