// Package core holds siki's scheduling rules, free of I/O, clocks, and
// randomness. Reduce replays the event log into a State. State makes the
// decisions that need the whole project (Decide, Relaunches, Apply), Task
// validates the writes for one task, and Queue grants resource requests.
// Each returns the events to append.
package core

import (
	"errors"
	"fmt"
	"slices"

	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// State is the replay of a project's event log.
type State struct {
	Paused  bool
	PlanSeq int64   // seq of the last plan.applied (§4.6)
	Tasks   []*Task // plan order, then history
	Queue   Queue
	byID    map[string]*Task
}

// Task returns the task with the given ID, or nil.
func (s *State) Task(id string) *Task { return s.byID[id] }

// Lookup returns the task with the given ID, or an error wrapping ErrNotFound.
func (s *State) Lookup(id string) (*Task, error) {
	if t := s.byID[id]; t != nil {
		return t, nil
	}
	return nil, fmt.Errorf("task %s: %w", id, ErrNotFound)
}

// Holders returns the holdings of the resource, in plan order.
func (s *State) Holders(resource string) []Holding {
	var hs []Holding
	for _, t := range s.Tasks {
		for _, h := range t.Holdings {
			if h.Resource == resource {
				hs = append(hs, h)
			}
		}
	}
	return hs
}

// RequestsFor returns the waiting requests that include the resource, in grant order.
func (s *State) RequestsFor(resource string) []Request {
	var reqs []Request
	for _, r := range s.Queue.InGrantOrder(s.Tasks) {
		if slices.Contains(r.Resources, resource) {
			reqs = append(reqs, r)
		}
	}
	return reqs
}

// RequestsOf returns the task's waiting requests, in arrival order.
func (s *State) RequestsOf(taskID string) []Request {
	var reqs []Request
	for _, r := range s.Queue.InGrantOrder(s.Tasks) {
		if r.TaskID == taskID {
			reqs = append(reqs, r)
		}
	}
	return reqs
}

// Retry validates siki task retry: every named task must be failed and in the plan.
func (s *State) Retry(ids []string) ([]event.Event, error) {
	if len(ids) == 0 {
		return nil, errors.New("no task named")
	}
	var events []event.Event
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		t, err := s.Lookup(id)
		if err != nil {
			return nil, err
		}
		e, err := t.Retry()
		if err != nil {
			return nil, err
		}
		events = append(events, e...)
	}
	return events, nil
}

// Reduce replays events into a State. Event types it does not know are
// skipped, so logs written by later versions stay readable (§11.1).
func Reduce(events []event.Event) (*State, error) {
	s := &State{byID: map[string]*Task{}}
	for _, e := range events {
		if err := s.apply(e); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *State) apply(e event.Event) error {
	switch e.Type {
	case event.PlanApplied:
		var d event.PlanData
		if err := e.Decode(&d); err != nil {
			return err
		}
		s.applyPlan(e.Seq, d.Plan)
		return nil
	case event.ProjectPaused:
		s.Paused = true
		return nil
	case event.ProjectResumed:
		s.Paused = false
		return nil
	}

	t := s.byID[e.TaskID]
	if t == nil {
		// Only tasks that never started are deleted, and no task event names them.
		return nil
	}
	switch e.Type {
	case event.TaskStarted:
		var d event.StartedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.begin(d.Attempt, d.Token)
	case event.TaskRelaunched:
		s.Queue.dropTask(t.ID)
	case event.TaskDone:
		t.finish(Done, nil)
		s.Queue.dropTask(t.ID)
	case event.TaskFailed:
		var d event.FailedData
		if len(e.Data) > 0 {
			if err := e.Decode(&d); err != nil {
				return err
			}
		}
		t.finish(Failed, d.ExitCode)
		s.Queue.dropTask(t.ID)
	case event.TaskRetried:
		t.reset()
	case event.OutputsSet:
		var d event.OutputsData
		if err := e.Decode(&d); err != nil {
			return err
		}
		for k, v := range d.Outputs {
			t.Outputs[k] = v
		}
	case event.MilestoneReached:
		var d event.MilestoneData
		if err := e.Decode(&d); err != nil {
			return err
		}
		if !slices.Contains(t.Milestones, d.Milestone) {
			t.Milestones = append(t.Milestones, d.Milestone)
		}
	case event.ResourceRequested:
		var d event.ResourcesData
		if err := e.Decode(&d); err != nil {
			return err
		}
		s.Queue.add(Request{Seq: e.Seq, TaskID: t.ID, Attempt: t.Attempt, Resources: d.Resources, Since: e.Time})
	case event.ResourceWithdrawn:
		var d event.ResourcesData
		if err := e.Decode(&d); err != nil {
			return err
		}
		s.Queue.settle(d.RequestSeq, false)
	case event.ResourceGranted:
		var d event.ResourcesData
		if err := e.Decode(&d); err != nil {
			return err
		}
		s.Queue.settle(d.RequestSeq, true)
		t.grant(d.Resources, e.Time)
	case event.ResourceReleased:
		var d event.ResourcesData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.release(d.Resources)
	}
	return nil
}

// applyPlan makes p the plan. Tasks missing from p are deleted if they never
// started and kept as history otherwise (§4.6).
func (s *State) applyPlan(seq int64, p plan.Plan) {
	tasks := make([]*Task, 0, len(p.Tasks))
	inPlan := make(map[string]bool, len(p.Tasks))
	for _, pt := range p.Tasks {
		t := s.byID[pt.ID]
		if t == nil {
			t = &Task{ID: pt.ID, State: Pending, Outputs: map[string]string{}}
			s.byID[pt.ID] = t
		}
		t.Title, t.Deps, t.Vars, t.InPlan = pt.Title, pt.Deps, pt.Vars, true
		tasks = append(tasks, t)
		inPlan[pt.ID] = true
	}
	for _, t := range s.Tasks {
		if inPlan[t.ID] {
			continue
		}
		if t.Attempt == 0 {
			delete(s.byID, t.ID)
			continue
		}
		t.InPlan = false
		tasks = append(tasks, t)
	}
	s.Tasks = tasks
	s.PlanSeq = seq
}
