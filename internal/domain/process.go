package domain

// ProcessEdge aggregates real persisted operation_transitions along a directed
// (FromState -> ToState) lifecycle edge.
type ProcessEdge struct {
	FromState       string
	ToState         string
	TransitionCount int64
	OperationCount  int64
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
	Nodes          []ProcessNode
	Edges          []ProcessEdge
}
