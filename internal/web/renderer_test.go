package web

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"

	"github.com/Aparnap2/flowguard/internal/domain"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

func TestTemplatesRenderEveryPage(t *testing.T) {
	user := &domain.User{Email: "owner@example.com", Role: domain.RoleOwner, DisplayName: "Owner"}
	base := webui.BaseData{Title: "T", Version: "test", Env: "development", CSRF: "tok", User: user, CanManageUsers: true}

	cases := []struct {
		page string
		comp templ.Component
		want string
	}{
		{"login", webui.LoginPage(webui.LoginData{BaseData: webui.BaseData{Title: "Sign in", Version: "test", CSRF: "tok"}}), "Sign in"},
		{"dashboard", webui.DashboardPage(webui.DashboardData{
			BaseData: base,
			Status:   webui.StatusView{Healthy: true, LatencyMS: 1.2, Uptime: "1m", CheckedAt: time.Now()},
			Audit:    []webui.AuditRow{{Time: "now", Action: "auth.login.succeeded", Actor: "owner", Target: "me", IP: "1.2.3.4"}},
		}), "Recent activity"},
		{"users", webui.UsersPage(webui.UsersData{
			BaseData: base,
			IsOwner:  true,
			Users:    []webui.UserRow{{ID: "1", Email: "owner@example.com", Role: "owner", Active: true, LastLogin: "never", IsSelf: true}},
		}), "Add operator"},
		{"settings", webui.SettingsPage(webui.SettingsData{BaseData: base, SessionStarted: "today", SessionExpires: "tomorrow"}), "Profile"},
		{"error", webui.ErrorPage(webui.ErrorData{BaseData: base, Code: 404, Message: "not here"}), "not here"},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		if err := renderComponent(t.Context(), &buf, tc.comp); err != nil {
			t.Errorf("page %s: %v", tc.page, err)
			continue
		}
		out := buf.String()
		if !strings.Contains(out, tc.want) {
			t.Errorf("page %s missing %q", tc.page, tc.want)
		}
		if !strings.Contains(out, "<!doctype html>") {
			t.Errorf("page %s missing doctype", tc.page)
		}
		if tc.page != "login" && !strings.Contains(out, `action="/logout"`) {
			t.Errorf("page %s missing sign-out form", tc.page)
		}
	}
}

func TestTemplatesRenderStatusPartial(t *testing.T) {
	var buf bytes.Buffer
	if err := renderComponent(t.Context(), &buf, webui.StatusPartial(webui.StatusView{Healthy: true, LatencyMS: 2.5, Uptime: "5m", CheckedAt: time.Now()})); err != nil {
		t.Fatalf("render partial: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "<html") || strings.Contains(out, "<!doctype") {
		t.Fatalf("partial contains page layout: %s", out)
	}
	if !strings.Contains(out, "Operational") {
		t.Fatalf("partial missing status: %s", out)
	}
}
