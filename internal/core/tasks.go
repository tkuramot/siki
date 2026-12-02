package core

import (
	"fmt"
	"slices"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Tasks is the project's tasks in priority order, the plan's then history,
// and the dependency graph between them. It holds the rules that span tasks:
// whether a dependency is satisfied, speculation depth, checking a new plan
// against the tasks as they are, and which waiting requests to grant (§4.4).
type Tasks struct {
	list []*Task
	byID map[string]*Task
}

// All returns the tasks in priority order. The caller must not modify the slice.
func (ts *Tasks) All() []*Task { return ts.list }

// Get returns the task with the given ID, or nil.
func (ts *Tasks) Get(id string) *Task { return ts.byID[id] }

// Lookup returns the task with the given ID, or an error wrapping ErrNotFound.
func (ts *Tasks) Lookup(id string) (*Task, error) {
	if t := ts.byID[id]; t != nil {
		return t, nil
	}
	return nil, fmt.Errorf("task %s: %w", id, ErrNotFound)
}

// DepWaits returns a Wait for each dependency of t that is not satisfied (§4.3).
func (ts *Tasks) DepWaits(decl *config.Declarations, t *Task) []Wait {
	var waits []Wait
	for _, d := range t.Deps {
		if w, ok := ts.DepWait(decl, d); ok {
			waits = append(waits, w)
		}
	}
	return waits
}

// DepWait returns why the dependency is not satisfied, and false if it is (§4.3).
func (ts *Tasks) DepWait(decl *config.Declarations, d plan.Dep) (Wait, bool) {
	dep := ts.Get(d.TaskID)
	switch {
	case dep != nil && dep.State == Done:
		return Wait{}, false
	case dep == nil || d.Milestone == "":
		return Wait{Kind: WaitDepDone, TaskID: d.TaskID, Milestone: d.Milestone}, true
	case dep.State != Active || !slices.Contains(dep.Milestones, d.Milestone):
		return Wait{Kind: WaitMilestone, TaskID: d.TaskID, Milestone: d.Milestone}, true
	}
	if n := ts.speculationDepth(d.TaskID, map[string]int{}); n > decl.Limits.SpeculationDepth {
		return Wait{Kind: WaitDepth, TaskID: d.TaskID, Milestone: d.Milestone, Depth: n}, true
	}
	return Wait{}, false
}

// speculationDepth is the length of the longest chain of not-done tasks that
// starts at id and follows milestone edges, id included (§4.3). Plans are
// acyclic, so the recursion ends; memo keeps it linear.
func (ts *Tasks) speculationDepth(id string, memo map[string]int) int {
	t := ts.Get(id)
	if t == nil || t.State == Done {
		return 0
	}
	if n, ok := memo[id]; ok {
		return n
	}
	longest := 0
	for _, d := range t.Deps {
		if d.Milestone != "" {
			longest = max(longest, ts.speculationDepth(d.TaskID, memo))
		}
	}
	memo[id] = longest + 1
	return longest + 1
}

// Holders returns the holdings of the resource, in priority order.
func (ts *Tasks) Holders(resource string) []Holding {
	var hs []Holding
	for _, t := range ts.list {
		for _, h := range t.Holdings {
			if h.Resource == resource {
				hs = append(hs, h)
			}
		}
	}
	return hs
}

// Waiters returns the waiting requests that include the resource, in grant
// order: tasks earlier in priority order first (§4.4).
func (ts *Tasks) Waiters(resource string) []Request {
	var reqs []Request
	for _, t := range ts.list {
		if t.WaitingRequest != nil && slices.Contains(t.WaitingRequest.Resources, resource) {
			reqs = append(reqs, *t.WaitingRequest)
		}
	}
	return reqs
}

// decideGrants returns a grant for each waiting request that can be granted
// in full, in grant order. A request that cannot be granted yet does not
// block later ones; a resource the task already holds takes no further unit.
func (ts *Tasks) decideGrants(decl *config.Declarations) []event.Event {
	granting := map[string]int{} // units granted by this decision, not yet in any Holdings
	full := func(resource string) bool {
		return len(ts.Holders(resource))+granting[resource] >= decl.Capacity(resource)
	}
	var decisions []event.Event
	for _, t := range ts.list {
		r := t.WaitingRequest
		if r == nil {
			continue
		}
		// One waiting request per task, so no grant in this loop changes what t holds.
		need := t.unheld(r.Resources)
		if slices.ContainsFunc(need, full) {
			continue
		}
		for _, name := range need {
			granting[name]++
		}
		decisions = append(decisions, t.event(event.ResourceGranted,
			event.ResourceGrantedData{Resources: r.Resources, RequestSeq: r.Seq})...)
	}
	return decisions
}

// waitingRequester returns the task whose waiting request was appended at seq, or nil.
func (ts *Tasks) waitingRequester(seq int64) *Task {
	for _, t := range ts.list {
		if t.WaitingRequest != nil && t.WaitingRequest.Seq == seq {
			return t
		}
	}
	return nil
}

// Diff checks p against the tasks as they are and the milestones in effect,
// and returns what applying it changes (§4.6). p must already satisfy
// plan.Validate.
func (ts *Tasks) Diff(p plan.Plan, decl *config.Declarations, opts ApplyOptions) ([]Change, error) {
	inPlan := make(map[string]bool, len(p.Tasks))
	for _, pt := range p.Tasks {
		inPlan[pt.ID] = true
	}

	moved := ts.moved(p)
	var changes []Change
	for _, pt := range p.Tasks {
		t := ts.Get(pt.ID)
		switch {
		case t == nil:
			changes = append(changes, Change{TaskID: pt.ID, Kind: ChangeAdded})
		case !t.InPlan:
			if !opts.AllowRestore {
				return nil, fmt.Errorf("task %s is history (%s); bringing it back needs --allow-restore", t.ID, t.State)
			}
			changes = append(changes, Change{TaskID: pt.ID, Kind: ChangeRestored, Fields: t.changedFields(pt)})
		default:
			f := t.changedFields(pt)
			if moved[pt.ID] {
				f = append(f, FieldOrder)
			}
			if len(f) > 0 {
				changes = append(changes, Change{TaskID: pt.ID, Kind: ChangeModified, Fields: f})
			}
		}
		for _, d := range pt.Deps {
			if d.Milestone != "" && !decl.HasMilestone(d.Milestone) {
				return nil, fmt.Errorf("task %s: milestone %q is not declared; declare it in siki.yaml and run siki project load", pt.ID, d.Milestone)
			}
			if err := ts.checkDep(inPlan, pt.ID, d); err != nil {
				return nil, err
			}
		}
	}

	for _, t := range ts.list {
		if !t.InPlan || inPlan[t.ID] {
			continue
		}
		switch {
		case t.State == Active:
			return nil, fmt.Errorf("task %s (attempt %d) is active; stop it before removing it from the plan", t.ID, t.Attempt)
		case t.State != Done && !opts.AllowRemove:
			return nil, fmt.Errorf("task %s is %s; removing it from the plan needs --allow-remove", t.ID, t.State)
		default:
			changes = append(changes, Change{TaskID: t.ID, Kind: ChangeRemoved})
		}
	}
	return changes, nil
}

// moved returns the tasks that stay in the plan but change position among
// those that stay; plan order is priority (§4.4).
func (ts *Tasks) moved(p plan.Plan) map[string]bool {
	stays := make(map[string]bool, len(p.Tasks))
	var after []string
	for _, pt := range p.Tasks {
		if t := ts.Get(pt.ID); t != nil && t.InPlan {
			stays[pt.ID] = true
			after = append(after, pt.ID)
		}
	}
	moved := map[string]bool{}
	i := 0
	for _, t := range ts.list {
		if !stays[t.ID] {
			continue
		}
		if t.ID != after[i] {
			moved[after[i]] = true
		}
		i++
	}
	return moved
}

// checkDep accepts a dependency on a task in the new plan or on a done task
// that will be history; nothing else could ever be satisfied (§4.6).
func (ts *Tasks) checkDep(inPlan map[string]bool, taskID string, d plan.Dep) error {
	if inPlan[d.TaskID] {
		return nil
	}
	dep := ts.Get(d.TaskID)
	switch {
	case dep == nil:
		return fmt.Errorf("task %s: dependency %s is neither in the plan nor done in history", taskID, d.TaskID)
	case dep.State != Done:
		return fmt.Errorf("task %s: dependency %s is %s and not in the plan; add it back or drop the dependency", taskID, d.TaskID, dep.State)
	}
	return nil
}

// checkMilestonesKept rejects milestones that leave out one a dependency of a
// task in the plan names, so the plan names only declared milestones (§4.3).
func (ts *Tasks) checkMilestonesKept(milestones []string) error {
	for _, t := range ts.list {
		if !t.InPlan {
			continue
		}
		for _, d := range t.Deps {
			if d.Milestone != "" && !slices.Contains(milestones, d.Milestone) {
				return fmt.Errorf("task %s depends on milestone %s of %s; apply a plan without that dependency before dropping it",
					t.ID, d.Milestone, d.TaskID)
			}
		}
	}
	return nil
}

// checkRequestsKept rejects resources that drop one a waiting request names,
// which could never be granted, or that put a requested resource before one
// its task holds, so every waiting request keeps the order that rules out
// deadlock (§4.4).
func (ts *Tasks) checkRequestsKept(decl *config.Declarations) error {
	for _, t := range ts.list {
		r := t.WaitingRequest
		if r == nil {
			continue
		}
		need := t.unheld(r.Resources)
		for _, name := range need {
			if decl.ResourceIndex(name) < 0 {
				return fmt.Errorf("task %s (attempt %d) waits for resource %s; it cannot be dropped until the request is settled",
					t.ID, t.Attempt, name)
			}
		}
		if res, held, ok := t.outOfOrder(decl, need); ok {
			return fmt.Errorf("task %s (attempt %d) holds %s and waits for %s, which the new order puts before it",
				t.ID, t.Attempt, held, res)
		}
	}
	return nil
}

// replace makes p the plan, as Reduce applies plan.applied. Tasks missing
// from p are deleted if they never started and kept as history otherwise (§4.6).
func (ts *Tasks) replace(p plan.Plan) {
	if ts.byID == nil {
		ts.byID = map[string]*Task{}
	}
	list := make([]*Task, 0, len(p.Tasks))
	inPlan := make(map[string]bool, len(p.Tasks))
	for _, pt := range p.Tasks {
		t := ts.byID[pt.ID]
		if t == nil {
			t = &Task{ID: pt.ID, State: Pending, Outputs: map[string]string{}}
			ts.byID[pt.ID] = t
		}
		t.Title, t.Deps, t.Vars, t.InPlan = pt.Title, pt.Deps, pt.Vars, true
		list = append(list, t)
		inPlan[pt.ID] = true
	}
	for _, t := range ts.list {
		if inPlan[t.ID] {
			continue
		}
		if t.Attempt == 0 {
			delete(ts.byID, t.ID)
			continue
		}
		t.InPlan = false
		list = append(list, t)
	}
	ts.list = list
}
