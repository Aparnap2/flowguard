package web

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"

	"github.com/Aparnap2/flowguard/internal/domain"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

var stageOrder = map[string]int{
	"received":            1,
	"validating":          2,
	"processing":          3,
	"verifying":           4,
	"verified":            5,
	"partially_completed": 6,
	"unknown":             7,
	"failed":              8,
	"rejected":            9,
	"cancelled":           10,
}

func (s *Server) processExplorerPage(w http.ResponseWriter, r *http.Request) {
	if s.process == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Process Explorer is not configured.")
		return
	}
	opType := r.URL.Query().Get("type")
	mode := r.URL.Query().Get("mode")
	if mode != "latency" {
		mode = "frequency"
	}

	graph, err := s.process.GetProcessGraph(r.Context(), opType)
	if err != nil {
		s.log.ErrorContext(r.Context(), "load process graph", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load process graph.")
		return
	}

	totalOps := graph.TotalOps
	if totalOps == 0 {
		for _, n := range graph.Nodes {
			if n.OperationCount > totalOps {
				totalOps = n.OperationCount
			}
		}
	}

	// Build canonical lifecycle stage bands.
	nodes := append([]domain.ProcessNode(nil), graph.Nodes...)
	sort.Slice(nodes, func(i, j int) bool {
		oi, oki := stageOrder[nodes[i].State]
		oj, okj := stageOrder[nodes[j].State]
		if !oki {
			oi = 99
		}
		if !okj {
			oj = 99
		}
		if oi != oj {
			return oi < oj
		}
		return nodes[i].State < nodes[j].State
	})

	stageBands := make([]webui.ProcessStageBand, 0, len(nodes))
	for _, n := range nodes {
		pct := 0.0
		if totalOps > 0 {
			pct = float64(n.OperationCount) * 100.0 / float64(totalOps)
		}
		rework := n.EntryCount - n.OperationCount
		if rework < 0 {
			rework = 0
		}
		stageBands = append(stageBands, webui.ProcessStageBand{
			State:          n.State,
			StateClass:     opStateClass(domain.OperationState(n.State)),
			BarClass:       stageBarClass(n.State),
			WidthClass:     bucketWidthClass(pct),
			OperationCount: n.OperationCount,
			EntryCount:     n.EntryCount,
			ReworkCount:    rework,
			SharePct:       fmt.Sprintf("%.0f%%", pct),
			Href:           operationsHref(graph.OperationType, "state", n.State, "", ""),
		})
	}

	// Build transition bands with real measured latency & rework classification.
	var maxTrans int64 = 1
	var maxAvgMs int64 = 1
	var reworkHits int64
	var bottleneck domain.ProcessEdge
	for _, e := range graph.Edges {
		if e.TransitionCount > maxTrans {
			maxTrans = e.TransitionCount
		}
		if e.FromState != "start" && e.AvgDurationMs > maxAvgMs {
			maxAvgMs = e.AvgDurationMs
			bottleneck = e
		}
		if isReworkEdge(e.FromState, e.ToState) {
			reworkHits += e.TransitionCount
		}
	}

	// Sort table rows according to active mode.
	edges := append([]domain.ProcessEdge(nil), graph.Edges...)
	if mode == "latency" {
		sort.Slice(edges, func(i, j int) bool {
			if edges[i].AvgDurationMs != edges[j].AvgDurationMs {
				return edges[i].AvgDurationMs > edges[j].AvgDurationMs
			}
			return edges[i].TransitionCount > edges[j].TransitionCount
		})
	} else {
		sort.Slice(edges, func(i, j int) bool {
			if edges[i].TransitionCount != edges[j].TransitionCount {
				return edges[i].TransitionCount > edges[j].TransitionCount
			}
			return edges[i].FromState < edges[j].FromState
		})
	}

	table := make([]webui.ProcessEdgeRow, 0, len(edges))
	deviations := make([]webui.ProcessEdgeRow, 0, 6)
	reworkRows := make([]webui.ProcessEdgeRow, 0, 6)

	for _, e := range edges {
		rework := isReworkEdge(e.FromState, e.ToState)
		exc := isExceptionState(e.ToState)
		barPct := float64(e.TransitionCount) * 100.0 / float64(maxTrans)
		if mode == "latency" {
			barPct = float64(e.AvgDurationMs) * 100.0 / float64(maxAvgMs)
		}
		barCls := stageBarClass(e.ToState)
		switch {
		case rework:
			barCls = "pb-bar-rework"
		case mode == "latency" && e.AvgDurationMs >= 60_000:
			barCls = "pb-bar-bad"
		case mode == "latency" && e.AvgDurationMs >= 20_000:
			barCls = "pb-bar-warn"
		}

		share := 0.0
		if totalOps > 0 {
			share = float64(e.OperationCount) * 100.0 / float64(totalOps)
		}

		row := webui.ProcessEdgeRow{
			FromState:       e.FromState,
			ToState:         e.ToState,
			StateClass:      opStateClass(domain.OperationState(e.ToState)),
			BarClass:        barCls,
			WidthClass:      bucketWidthClass(barPct),
			TransitionCount: e.TransitionCount,
			OperationCount:  e.OperationCount,
			AvgDuration:     formatDurationMs(e.AvgDurationMs),
			P95Duration:     formatDurationMs(e.P95DurationMs),
			MaxDuration:     formatDurationMs(e.MaxDurationMs),
			IsRework:        rework,
			IsException:     exc,
			SharePct:        fmt.Sprintf("%.0f%%", share),
			Href:            operationsHref(graph.OperationType, "", "", e.FromState, e.ToState),
		}
		table = append(table, row)
		if exc && len(deviations) < 6 {
			deviations = append(deviations, row)
		}
		if rework && len(reworkRows) < 6 {
			reworkRows = append(reworkRows, row)
		}
	}

	yield := "—"
	if totalOps > 0 {
		yield = fmt.Sprintf("%.1f%%", float64(graph.VerifiedOps)*100.0/float64(totalOps))
	}
	bLabel := "—"
	bTime := "—"
	bHref := "/operations"
	if bottleneck.ToState != "" && bottleneck.AvgDurationMs > 0 {
		bLabel = bottleneck.FromState + " → " + bottleneck.ToState
		bTime = formatDurationMs(bottleneck.AvgDurationMs)
		bHref = operationsHref(graph.OperationType, "", "", bottleneck.FromState, bottleneck.ToState)
	}

	data := webui.ProcessExplorerData{
		BaseData:        s.baseData(w, r, "Process Explorer", "process"),
		OperationType:   graph.OperationType,
		Mode:            mode,
		AvailableTypes:  graph.AvailableTypes,
		TotalOps:        totalOps,
		VerifiedOps:     graph.VerifiedOps,
		VerifiedYield:   yield,
		AvgCycleLabel:   formatDurationMs(graph.AvgCycleMs),
		ReworkHits:      reworkHits,
		TotalEdges:      len(table),
		BottleneckLabel: bLabel,
		BottleneckTime:  bTime,
		BottleneckHref:  bHref,
		StageBands:      stageBands,
		TransitionTable: table,
		Deviations:      deviations,
		ReworkRows:      reworkRows,
	}
	s.renderPage(w, r, http.StatusOK, webui.ProcessExplorerPage(data))
}

func isReworkEdge(from, to string) bool {
	if from == "" || from == "start" {
		return false
	}
	if from == "unknown" || from == "partially_completed" {
		return to == "verifying" || to == "processing"
	}
	fo, fOK := stageOrder[from]
	toO, tOK := stageOrder[to]
	return fOK && tOK && toO <= fo
}

func isExceptionState(state string) bool {
	switch domain.OperationState(state) {
	case domain.OperationStateFailed, domain.OperationStateRejected,
		domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted:
		return true
	default:
		return false
	}
}

func stageBarClass(state string) string {
	switch domain.OperationState(state) {
	case domain.OperationStateVerified:
		return "pb-bar-ok"
	case domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted, domain.OperationStateVerifying:
		return "pb-bar-warn"
	case domain.OperationStateFailed, domain.OperationStateRejected:
		return "pb-bar-bad"
	default:
		return "pb-bar-muted"
	}
}

func bucketWidthClass(pct float64) string {
	if pct <= 0 {
		return "wf-w-0"
	}
	b := int((pct+2.5)/5.0) * 5
	if b < 5 {
		b = 5
	}
	if b > 100 {
		b = 100
	}
	return fmt.Sprintf("wf-w-%d", b)
}

func formatDurationMs(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := float64(ms) / 1000.0
	if sec < 60 {
		return fmt.Sprintf("%.1fs", sec)
	}
	mins := int(sec) / 60
	rem := int(sec) % 60
	return fmt.Sprintf("%dm %ds", mins, rem)
}

func operationsHref(opType, stateKey, stateVal, fromState, toState string) string {
	q := url.Values{}
	if stateKey != "" && stateVal != "" {
		q.Set(stateKey, stateVal)
	}
	if fromState != "" && toState != "" {
		q.Set("from", fromState)
		q.Set("to", toState)
	}
	if opType != "" {
		q.Set("type", opType)
	}
	if len(q) == 0 {
		return "/operations"
	}
	return "/operations?" + q.Encode()
}
