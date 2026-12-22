package domain

// ProcessEdge aggregates real persisted operation_transitions along a directed
// (FromState -> ToState) lifecycle edge, including measured elapsed time since
// the operation's previous transition.
type ProcessEdge struct {
	FromState       string
	ToState         string
	TransitionCount int64
	OperationCount  int64
	AvgDurationMs   int64
	P95DurationMs   int64
	MaxDurationMs   int64
}

// ProcessNode aggregates real persisted entries into a lifecycle state.
type ProcessNode struct {
	State          string
	EntryCount     int64
	OperationCount int64
}

// ProcessGraph holds the derived process map computed exclusively from
// persisted operation_transitions in PostgreSQL.
type ProcessGraph struct {
	OperationType  string
	AvailableTypes []string
	TotalOps       int64
	VerifiedOps    int64
	AvgCycleMs     int64
	Nodes          []ProcessNode
	Edges          []ProcessEdge
}
