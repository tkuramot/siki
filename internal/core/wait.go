package core

import (
	"fmt"
	"slices"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/plan"
)

// WaitKind is why a pending task cannot start yet.
type WaitKind string

// Wait kinds.
const (
	WaitPaused    WaitKind = "paused"            // the project is paused
	WaitDone      WaitKind = "done"              // a dependency is not done
	WaitMilestone WaitKind = "milestone"         // a dependency has not reached the milestone
	WaitDepth     WaitKind = "speculation-depth" // the milestone edge exceeds max_speculation_depth
)

// Wait is one reason a pending task cannot start yet.
type Wait struct {
	Kind      WaitKind
	TaskID    string // the dependency, unless Kind is WaitPaused
	Milestone string
	Depth     int // for WaitDepth: the edge's depth, above the limit
}

// String describes the wait for people.
func (w Wait) String() string {
	switch w.Kind {
	case WaitPaused:
		return "project paused"
	case WaitMilestone:
		return fmt.Sprintf("waits for %s to reach %s", w.TaskID, w.Milestone)
	case WaitDepth:
		return fmt.Sprintf("waits for %s to be done (speculation depth %d)", w.TaskID, w.Depth)
	default:
		return fmt.Sprintf("waits for %s to be done", w.TaskID)
	}
}

// Blockers returns why a pending task cannot start yet; none means it can (§9.4).
func (s *State) Blockers(cfg *config.Config, t *Task) []Wait {
	var waits []Wait
	if s.Paused {
		waits = append(waits, Wait{Kind: WaitPaused})
	}
	for _, d := range t.Deps {
		if w, ok := s.DepWait(cfg, d); ok {
			waits = append(waits, w)
		}
	}
	return waits
}

// DepWait returns why the dependency is not satisfied, and false if it is (§4.3).
func (s *State) DepWait(cfg *config.Config, d plan.Dep) (Wait, bool) {
	dep := s.Task(d.TaskID)
	switch {
	case dep != nil && dep.State == Done:
		return Wait{}, false
	case dep == nil || d.Milestone == "":
		return Wait{Kind: WaitDone, TaskID: d.TaskID}, true
	case dep.State != Active || !slices.Contains(dep.Milestones, d.Milestone):
		return Wait{Kind: WaitMilestone, TaskID: d.TaskID, Milestone: d.Milestone}, true
	}
	if n := s.speculationDepth(d.TaskID, map[string]int{}); n > cfg.MaxSpeculationDepth {
		return Wait{Kind: WaitDepth, TaskID: d.TaskID, Milestone: d.Milestone, Depth: n}, true
	}
	return Wait{}, false
}

// speculationDepth is the length of the longest chain of not-done tasks that
// starts at id and follows milestone edges, id included (§4.3). Plans are
// acyclic, so the recursion ends; memo keeps it linear.
func (s *State) speculationDepth(id string, memo map[string]int) int {
	t := s.Task(id)
	if t == nil || t.State == Done {
		return 0
	}
	if n, ok := memo[id]; ok {
		return n
	}
	longest := 0
	for _, d := range t.Deps {
		if d.Milestone != "" {
			longest = max(longest, s.speculationDepth(d.TaskID, memo))
		}
	}
	memo[id] = longest + 1
	return longest + 1
}
