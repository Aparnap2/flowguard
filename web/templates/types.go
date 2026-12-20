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

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
