package web

import (
	"fmt"
	"net/http"

	"github.com/Aparnap2/flowguard/internal/domain"
	webui "github.com/Aparnap2/flowguard/web/templates"
)

type nodeCoords struct {
	x, y int
}

// Deterministic horizontal layout across FlowGuard's real lifecycle columns.
var processLayout = map[string]nodeCoords{
	"received":            {x: 30, y: 155},
	"validating":          {x: 245, y: 155},
	"processing":          {x: 460, y: 155},
	"verifying":           {x: 675, y: 155},
	"verified":            {x: 910, y: 35},
	"partially_completed": {x: 910, y: 120},
	"unknown":             {x: 910, y: 205},
	"failed":              {x: 910, y: 290},
	"rejected":            {x: 460, y: 290},
}

const (
	processNodeW = 165
	processNodeH = 62
)

func (s *Server) processExplorerPage(w http.ResponseWriter, r *http.Request) {
	if s.process == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "Process Explorer is not configured.")
		return
	}
	opType := r.URL.Query().Get("type")
	graph, err := s.process.GetProcessGraph(r.Context(), opType)
	if err != nil {
		s.log.ErrorContext(r.Context(), "load process graph", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Could not load process graph.")
		return
	}

	nodes := make([]webui.ProcessNodeView, 0, len(graph.Nodes))
	pos := make(map[string]nodeCoords, len(graph.Nodes))
	var totalOps int64
	for idx, n := range graph.Nodes {
		c, ok := processLayout[n.State]
		if !ok {
			c = nodeCoords{x: 40 + (idx%4)*250, y: 300}
		}
		pos[n.State] = c
		stroke, fill, text := nodeColors(n.State)
		nodes = append(nodes, webui.ProcessNodeView{
			State:          n.State,
			Label:          n.State,
			X:              c.x,
			Y:              c.y,
			Width:          processNodeW,
			Height:         processNodeH,
			OperationCount: n.OperationCount,
			EntryCount:     n.EntryCount,
			StrokeColor:    stroke,
			FillColor:      fill,
			TextColor:      text,
			Href:           "/operations?state=" + n.State,
		})
		if n.OperationCount > totalOps {
			totalOps = n.OperationCount
		}
	}

	var maxTrans int64 = 1
	for _, e := range graph.Edges {
		if e.TransitionCount > maxTrans {
			maxTrans = e.TransitionCount
		}
	}

	edges := make([]webui.ProcessEdgeView, 0, len(graph.Edges))
	table := make([]webui.ProcessEdgeRow, 0, len(graph.Edges))
	for _, e := range graph.Edges {
		href := "/operations?state=" + e.ToState
		table = append(table, webui.ProcessEdgeRow{
			FromState:       e.FromState,
			ToState:         e.ToState,
			StateClass:      opStateClass(domain.OperationState(e.ToState)),
			TransitionCount: e.TransitionCount,
			OperationCount:  e.OperationCount,
			Href:            href,
		})
		if e.FromState == "start" {
			continue
		}
		src, okS := pos[e.FromState]
		dst, okD := pos[e.ToState]
		if !okS || !okD {
			continue
		}
		x1 := src.x + processNodeW
		y1 := src.y + processNodeH/2
		x2 := dst.x
		y2 := dst.y + processNodeH/2
		var pathD string
		var lx, ly int
		if dst.x-x1 > 100 {
			// Skip-column edge: arc cleanly beneath intermediate stage nodes.
			x1 = src.x + processNodeW/2
			y1 = src.y + processNodeH
			arcY := src.y + processNodeH + 74
			if dst.y+processNodeH+24 > arcY {
				arcY = dst.y + processNodeH + 24
			}
			cx1 := x1 + (x2-x1)/3
			cx2 := x2 - (x2-x1)/5
			pathD = fmt.Sprintf("M %d %d C %d %d, %d %d, %d %d", x1, y1, cx1, arcY, cx2, arcY, x2, y2)
			lx = (x1 + x2) / 2
			ly = arcY - 12
		} else {
			cx := (x1 + x2) / 2
			pathD = fmt.Sprintf("M %d %d C %d %d, %d %d, %d %d", x1, y1, cx, y1, cx, y2, x2, y2)
			lx = cx
			ly = (y1 + y2) / 2
		}
		strokeW := 2
		if e.TransitionCount > 0 {
			strokeW = 2 + int((e.TransitionCount*3)/maxTrans)
		}
		stroke, _, _ := nodeColors(e.ToState)
		edges = append(edges, webui.ProcessEdgeView{
			FromState:       e.FromState,
			ToState:         e.ToState,
			PathD:           pathD,
			LabelX:          lx,
			LabelY:          ly,
			StrokeColor:     stroke,
			StrokeWidth:     strokeW,
			TransitionCount: e.TransitionCount,
			OperationCount:  e.OperationCount,
			Href:            href,
		})
	}

	data := webui.ProcessExplorerData{
		BaseData:        s.baseData(w, r, "Process Explorer", "process"),
		OperationType:   graph.OperationType,
		AvailableTypes:  graph.AvailableTypes,
		TotalNodes:      len(nodes),
		TotalEdges:      len(table),
		TotalOps:        totalOps,
		Nodes:           nodes,
		Edges:           edges,
		TransitionTable: table,
	}
	s.renderPage(w, r, http.StatusOK, webui.ProcessExplorerPage(data))
}

func nodeColors(state string) (stroke, fill, text string) {
	switch domain.OperationState(state) {
	case domain.OperationStateVerified:
		return "#34d399", "#0b1f1a", "#a7f3d0"
	case domain.OperationStateUnknown, domain.OperationStatePartiallyCompleted, domain.OperationStateVerifying:
		return "#fbbf24", "#1f190d", "#fde68a"
	case domain.OperationStateFailed, domain.OperationStateRejected:
		return "#f87171", "#211114", "#fecaca"
	default:
		return "#64748b", "#111824", "#e2e8f0"
	}
}
