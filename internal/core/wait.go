package core

// WaitKind is what a task waits for.
type WaitKind string

// Wait kinds.
const (
	WaitPaused    WaitKind = "paused"            // the project is paused
	WaitDepDone   WaitKind = "done"              // a dependency is not done
	WaitMilestone WaitKind = "milestone"         // a dependency has not reached the milestone
	WaitDepth     WaitKind = "speculation-depth" // the milestone edge exceeds limits.speculation_depth
	WaitResource  WaitKind = "resource"          // an active task's request is not granted yet
)

// Wait is one thing a task waits for.
type Wait struct {
	Kind      WaitKind
	TaskID    string // the dependency, for the dependency kinds
	Milestone string
	Depth     int      // for WaitDepth: the edge's depth, above the limit
	Resources []string // for WaitResource
}
