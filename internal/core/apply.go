package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// ApplyOptions are the flags of siki project apply (§4.6).
type ApplyOptions struct {
	Base         *int64 // reject unless the last plan.applied has this seq
	AllowRemove  bool   // allow dropping tasks that are not done
	AllowRestore bool   // allow bringing history tasks back into the plan
}

// ChangeKind is what applying a plan does to one task.
type ChangeKind string

// Change kinds.
const (
	Added     ChangeKind = "add"
	Modified  ChangeKind = "modify"
	Restored  ChangeKind = "restore"
	Deleted   ChangeKind = "delete"
	ToHistory ChangeKind = "to-history"
)

// Change is one line of the diff apply prints.
type Change struct {
	TaskID string
	Kind   ChangeKind
	Fields []string // for Modified and Restored: which of title, deps, vars differ
}

// String formats the change as one line of the diff.
func (c Change) String() string {
	if len(c.Fields) == 0 {
		return fmt.Sprintf("%-10s %s", c.Kind, c.TaskID)
	}
	return fmt.Sprintf("%-10s %s (%s)", c.Kind, c.TaskID, strings.Join(c.Fields, ", "))
}

// Apply checks p against the project's state and returns the diff and the
// plan.applied to append. p must already satisfy plan.Validate.
func (s *State) Apply(p plan.Plan, opts ApplyOptions) ([]Change, []event.Event, error) {
	if opts.Base != nil && *opts.Base != s.PlanSeq {
		return nil, nil, fmt.Errorf("the plan changed since --base %d (now %d); re-read it and apply again", *opts.Base, s.PlanSeq)
	}

	inPlan := make(map[string]bool, len(p.Tasks))
	for _, t := range p.Tasks {
		inPlan[t.ID] = true
	}

	var changes []Change
	for _, pt := range p.Tasks {
		t := s.Task(pt.ID)
		switch {
		case t == nil:
			changes = append(changes, Change{TaskID: pt.ID, Kind: Added})
		case !t.InPlan:
			if !opts.AllowRestore {
				return nil, nil, fmt.Errorf("task %s is history (%s); bringing it back needs --allow-restore", t.ID, t.State)
			}
			changes = append(changes, Change{TaskID: pt.ID, Kind: Restored, Fields: diffFields(t, pt)})
		default:
			if f := diffFields(t, pt); len(f) > 0 {
				changes = append(changes, Change{TaskID: pt.ID, Kind: Modified, Fields: f})
			}
		}
		for _, d := range pt.Deps {
			if err := s.checkDep(inPlan, pt.ID, d); err != nil {
				return nil, nil, err
			}
		}
	}

	for _, t := range s.Tasks {
		if !t.InPlan || inPlan[t.ID] {
			continue
		}
		switch {
		case t.State == Active:
			return nil, nil, fmt.Errorf("task %s (attempt %d) is active; stop it before removing it from the plan", t.ID, t.Attempt)
		case t.State != Done && !opts.AllowRemove:
			return nil, nil, fmt.Errorf("task %s is %s; removing it from the plan needs --allow-remove", t.ID, t.State)
		case t.Attempt == 0:
			changes = append(changes, Change{TaskID: t.ID, Kind: Deleted})
		default:
			changes = append(changes, Change{TaskID: t.ID, Kind: ToHistory})
		}
	}

	return changes, []event.Event{event.New(event.PlanApplied, "", event.PlanData{Plan: p})}, nil
}

// checkDep accepts a dependency on a task in the new plan or on a done task
// that will be history; nothing else could ever be satisfied (§4.6).
func (s *State) checkDep(inPlan map[string]bool, taskID string, d plan.Dep) error {
	if inPlan[d.TaskID] {
		return nil
	}
	dep := s.Task(d.TaskID)
	switch {
	case dep == nil:
		return fmt.Errorf("task %s: dependency %s is neither in the plan nor done in history", taskID, d.TaskID)
	case dep.State != Done:
		return fmt.Errorf("task %s: dependency %s is %s and not in the plan; add it back or drop the dependency", taskID, d.TaskID, dep.State)
	}
	return nil
}

func diffFields(t *Task, pt plan.Task) []string {
	var fields []string
	if t.Title != pt.Title {
		fields = append(fields, "title")
	}
	if !slices.Equal(t.Deps, pt.Deps) {
		fields = append(fields, "deps")
	}
	if !maps.Equal(t.Vars, pt.Vars) {
		fields = append(fields, "vars")
	}
	return fields
}
