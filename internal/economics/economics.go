// Package economics implements PRD Module 5 calculations: unit economics per
// verified business outcome, deterministic maintenance backlog prioritization,
// and exportable weekly reliability reports. No fabricated cost estimates are
// produced when cost data is absent.
package economics

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// UnitEconomicsInput supplies measured operational counts and optional total
// attributable cost in minor currency units (e.g. cents).
type UnitEconomicsInput struct {
	EligibleOperations int64
	VerifiedOutcomes   int64
	FailedOperations   int64
	PartialOperations  int64
	UnknownOperations  int64
	ReworkTransitions  int64
	TotalCostCents     int64
	Currency           string
}

// UnitEconomics holds derived reliability economics per business outcome.
// CostPerVerifiedCents is nil when either no cost was supplied or zero
// operations were verified (preventing division by zero or fake numbers).
type UnitEconomics struct {
	EligibleOperations     int64
	VerifiedOutcomes       int64
	BusinessCompletionRate float64
	ReworkRatio            float64
	TotalCostCents         int64
	Currency               string
	CostPerVerifiedCents   *float64
}

// ComputeUnitEconomics calculates honest per-outcome unit economics.
func ComputeUnitEconomics(in UnitEconomicsInput) UnitEconomics {
	cur := strings.ToUpper(strings.TrimSpace(in.Currency))
	if cur == "" {
		cur = "USD"
	}
	out := UnitEconomics{
		EligibleOperations: in.EligibleOperations,
		VerifiedOutcomes:   in.VerifiedOutcomes,
		TotalCostCents:     in.TotalCostCents,
		Currency:           cur,
	}
	if in.EligibleOperations > 0 {
		out.BusinessCompletionRate = float64(in.VerifiedOutcomes) * 100.0 / float64(in.EligibleOperations)
		out.ReworkRatio = float64(in.ReworkTransitions) / float64(in.EligibleOperations)
	}
	if in.TotalCostCents > 0 && in.VerifiedOutcomes > 0 {
		cpv := float64(in.TotalCostCents) / float64(in.VerifiedOutcomes)
		out.CostPerVerifiedCents = &cpv
	}
	return out
}

// BacklogItem represents one evidence-backed maintenance task.
type BacklogItem struct {
	ID            string
	Title         string
	Severity      string // "critical", "error", "warning", "info"
	Occurrences   int
	EvidenceRef   string
	EstimatedMins int
}

var severityRank = map[string]int{
	"critical": 4,
	"error":    3,
	"warning":  2,
	"info":     1,
}

// PrioritizeBacklog returns a sorted copy ordered by severity descending,
// occurrences descending, and title ascending.
func PrioritizeBacklog(items []BacklogItem) []BacklogItem {
	out := append([]BacklogItem(nil), items...)
	sort.Slice(out, func(i, j int) bool {
		ri := severityRank[strings.ToLower(out[i].Severity)]
		rj := severityRank[strings.ToLower(out[j].Severity)]
		if ri != rj {
			return ri > rj
		}
		if out[i].Occurrences != out[j].Occurrences {
			return out[i].Occurrences > out[j].Occurrences
		}
		return out[i].Title < out[j].Title
	})
	return out
}

// WeeklyReport bundles unit economics and prioritized maintenance work for
// agency/operator reporting.
type WeeklyReport struct {
	WorkspaceName string
	PeriodStart   time.Time
	PeriodEnd     time.Time
	Economics     UnitEconomics
	Backlog       []BacklogItem
}

// FormatWeeklyMarkdown renders a clean Markdown report suitable for client updates.
func FormatWeeklyMarkdown(r WeeklyReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# FlowGuard Weekly Reliability Report — %s\n\n", r.WorkspaceName)
	fmt.Fprintf(&b, "**Period:** %s to %s\n\n", r.PeriodStart.UTC().Format("2006-01-02"), r.PeriodEnd.UTC().Format("2006-01-02"))
	fmt.Fprintf(&b, "- **Eligible operations:** %d\n", r.Economics.EligibleOperations)
	fmt.Fprintf(&b, "- **Verified outcomes:** %d (%.1f%%)\n", r.Economics.VerifiedOutcomes, r.Economics.BusinessCompletionRate)
	fmt.Fprintf(&b, "- **Rework ratio:** %.2fx\n", r.Economics.ReworkRatio)
	if r.Economics.CostPerVerifiedCents != nil {
		fmt.Fprintf(&b, "- **Cost per verified outcome:** %.2f %s\n", *r.Economics.CostPerVerifiedCents/100.0, r.Economics.Currency)
	} else {
		b.WriteString("- **Cost per verified outcome:** N/A (no cost data supplied)\n")
	}
	b.WriteString("\n## Prioritized Maintenance Backlog\n\n")
	ranked := PrioritizeBacklog(r.Backlog)
	if len(ranked) == 0 {
		b.WriteString("_No maintenance items recorded for this period._\n")
		return b.String()
	}
	for _, it := range ranked {
		fmt.Fprintf(&b, "- **[%s]** %s (%dx · ref: `%s`)\n", strings.ToUpper(it.Severity), it.Title, it.Occurrences, it.EvidenceRef)
	}
	return b.String()
}
