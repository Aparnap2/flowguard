package economics

import (
	"strings"
	"testing"
	"time"
)

func TestComputeUnitEconomics(t *testing.T) {
	econ := ComputeUnitEconomics(UnitEconomicsInput{
		EligibleOperations: 20,
		VerifiedOutcomes:   15,
		ReworkTransitions:  5,
		TotalCostCents:     3000,
		Currency:           "usd",
	})
	if econ.BusinessCompletionRate != 75.0 {
		t.Fatalf("expected 75.0%% completion rate, got %.2f", econ.BusinessCompletionRate)
	}
	if econ.CostPerVerifiedCents == nil || *econ.CostPerVerifiedCents != 200.0 {
		t.Fatalf("expected 200 cents per verified outcome, got %v", econ.CostPerVerifiedCents)
	}
	if econ.ReworkRatio != 0.25 {
		t.Fatalf("expected 0.25 rework ratio, got %.2f", econ.ReworkRatio)
	}

	// Never fabricate cost when no cost data is supplied or zero verified outcomes exist.
	noCost := ComputeUnitEconomics(UnitEconomicsInput{EligibleOperations: 10, VerifiedOutcomes: 8})
	if noCost.CostPerVerifiedCents != nil {
		t.Fatalf("expected nil cost per verified outcome when TotalCostCents=0")
	}
	zeroVerified := ComputeUnitEconomics(UnitEconomicsInput{EligibleOperations: 10, TotalCostCents: 1000})
	if zeroVerified.CostPerVerifiedCents != nil {
		t.Fatalf("expected nil cost per verified outcome when VerifiedOutcomes=0")
	}
}

func TestPrioritizeBacklogAndWeeklyMarkdown(t *testing.T) {
	backlog := []BacklogItem{
		{ID: "1", Title: "low info", Severity: "info", Occurrences: 10, EvidenceRef: "ev:1"},
		{ID: "2", Title: "video timeout", Severity: "error", Occurrences: 2, EvidenceRef: "ev:2"},
		{ID: "3", Title: "double charge", Severity: "critical", Occurrences: 1, EvidenceRef: "ev:3"},
		{ID: "4", Title: "invoice mismatch", Severity: "error", Occurrences: 5, EvidenceRef: "ev:4"},
	}
	ranked := PrioritizeBacklog(backlog)
	if ranked[0].ID != "3" || ranked[1].ID != "4" || ranked[2].ID != "2" || ranked[3].ID != "1" {
		t.Fatalf("unexpected backlog order: %+v", ranked)
	}

	md := FormatWeeklyMarkdown(WeeklyReport{
		WorkspaceName: "Acme Agency",
		PeriodStart:   time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC),
		PeriodEnd:     time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC),
		Economics:     ComputeUnitEconomics(UnitEconomicsInput{EligibleOperations: 10, VerifiedOutcomes: 8, TotalCostCents: 1600, Currency: "USD"}),
		Backlog:       backlog,
	})
	for _, want := range []string{"Acme Agency", "80.0%", "2.00 USD", "[CRITICAL]", "double charge"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected %q in weekly markdown:\n%s", want, md)
		}
	}
}
