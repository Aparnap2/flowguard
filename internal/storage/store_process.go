package storage

import (
	"context"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage/sqlcgen"
)

// ListOperationIDsByTransition returns distinct operation IDs that recorded the
// directed transition (fromState -> toState). Empty from_state is matched as "start".
func (s *Store) ListOperationIDsByTransition(ctx context.Context, fromState, toState string) ([]uuid.UUID, error) {
	return s.q.ListOperationIDsByTransition(ctx, sqlcgen.ListOperationIDsByTransitionParams{
		FromState: fromState,
		ToState:   toState,
	})
}

// GetProcessGraph computes the directed state-transition process map strictly
// from persisted operation_transitions in PostgreSQL.
func (s *Store) GetProcessGraph(ctx context.Context, operationType string) (domain.ProcessGraph, error) {
	types, err := s.q.ListOperationTypes(ctx)
	if err != nil {
		return domain.ProcessGraph{}, err
	}
	summary, err := s.q.GetProcessSummary(ctx, operationType)
	if err != nil {
		return domain.ProcessGraph{}, err
	}
	nodeRows, err := s.q.GetProcessNodeCounts(ctx, operationType)
	if err != nil {
		return domain.ProcessGraph{}, err
	}
	edgeRows, err := s.q.GetProcessTransitions(ctx, operationType)
	if err != nil {
		return domain.ProcessGraph{}, err
	}

	nodes := make([]domain.ProcessNode, 0, len(nodeRows))
	for _, r := range nodeRows {
		nodes = append(nodes, domain.ProcessNode{
			State:          r.State,
			EntryCount:     r.EntryCount,
			OperationCount: r.OperationCount,
		})
	}
	edges := make([]domain.ProcessEdge, 0, len(edgeRows))
	for _, r := range edgeRows {
		edges = append(edges, domain.ProcessEdge{
			FromState:       r.FromState,
			ToState:         r.ToState,
			TransitionCount: r.TransitionCount,
			OperationCount:  r.OperationCount,
			AvgDurationMs:   r.AvgDurationMs,
			P95DurationMs:   r.P95DurationMs,
			MaxDurationMs:   r.MaxDurationMs,
		})
	}
	return domain.ProcessGraph{
		OperationType:  operationType,
		AvailableTypes: types,
		TotalOps:       summary.TotalOps,
		VerifiedOps:    summary.VerifiedOps,
		AvgCycleMs:     summary.AvgCycleMs,
		Nodes:          nodes,
		Edges:          edges,
	}, nil
}
