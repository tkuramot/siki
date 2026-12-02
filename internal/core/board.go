// Package core holds siki's scheduling rules, free of I/O, clocks, and
// randomness. Reduce replays the event log into a Board, made of Tasks. Each
// rule lives with what it is about: a Task validates the writes for itself,
// including its resource requests; Tasks checks dependencies and new plans and
// grants requests in priority order; and the Board adds the project-wide parts
// and combines them into run's decisions. Each returns the events to append.
package core

import (
	"errors"
	"fmt"
	"slices"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Board is the replay of a project's event log.
type Board struct {
	Paused  bool
	PlanSeq int64 // seq of the last plan.applied (§4.6)
	LastSeq int64 // seq of the last event, where a reader of the log starts from now (§5.4)
	Tasks   Tasks
	granted map[int64]bool // seqs of the resource requests that were granted
}

// Decide returns the decisions run appends for the board as it is: a start
// for every pending task in the plan with nothing to wait for, then every
// grantable resource request. newToken supplies the token of the attempt it
// starts for a task; the decision records only its hash.
func (b *Board) Decide(decl *config.Declarations, newToken func(taskID string) string) []event.Event {
	var decisions []event.Event
	for _, t := range b.Tasks.All() {
		if t.State == Pending && t.InPlan && len(b.Blockers(decl, t)) == 0 {
			e := event.New(event.TaskStarted, t.ID, event.TaskStartedData{TokenHash: event.HashToken(newToken(t.ID))})
			e.Attempt = t.Attempt + 1
			decisions = append(decisions, e)
		}
	}
	return append(decisions, b.Tasks.decideGrants(decl)...)
}

// Blockers returns why a pending task cannot start yet; none means it can (§9.4).
func (b *Board) Blockers(decl *config.Declarations, t *Task) []Wait {
	var waits []Wait
	if b.Paused {
		waits = append(waits, Wait{Kind: WaitPaused})
	}
	return append(waits, b.Tasks.DepWaits(decl, t)...)
}

// Waits returns what a task waits for: its blockers while pending in
// the plan, its resource requests while active.
func (b *Board) Waits(decl *config.Declarations, t *Task) []Wait {
	switch {
	case t.State == Pending && t.InPlan:
		return b.Blockers(decl, t)
	case t.State == Active:
		if t.WaitingRequest != nil {
			return []Wait{{Kind: WaitResource, Resources: t.WaitingRequest.Resources}}
		}
	}
	return nil
}

// DecideRelaunches returns a task.relaunched for every active task. run appends
// them on start, before any grant, so that no request of a killed pipeline
// is granted (§6.2).
func (b *Board) DecideRelaunches() []event.Event {
	var decisions []event.Event
	for _, t := range b.Tasks.All() {
		if t.State == Active {
			decisions = append(decisions, t.event(event.TaskRelaunched, nil)...)
		}
	}
	return decisions
}

// Apply validates siki project apply and returns the diff and the
// plan.applied to append. p must already satisfy plan.Validate.
func (b *Board) Apply(p plan.Plan, opts ApplyOptions) ([]Change, []event.Event, error) {
	if opts.BaseSeq != nil && *opts.BaseSeq != b.PlanSeq {
		return nil, nil, fmt.Errorf("the plan changed since --base-seq %d (now %d); re-read it and apply again", *opts.BaseSeq, b.PlanSeq)
	}
	changes, err := b.Tasks.Diff(p, opts)
	if err != nil || len(changes) == 0 {
		// An unchanged plan appends nothing, so it does not make other planners' --base-seq stale.
		return changes, nil, err
	}
	return changes, []event.Event{event.New(event.PlanApplied, "", event.PlanAppliedData{Plan: p})}, nil
}

// Retry validates siki task retry: every named task must be failed and in the plan.
func (b *Board) Retry(ids []string) ([]event.Event, error) {
	if len(ids) == 0 {
		return nil, errors.New("no task named")
	}
	var events []event.Event
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		t, err := b.Tasks.Lookup(id)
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

// Outcome reports whether the request appended at seq is still waiting and,
// if not, whether it was granted rather than dropped.
func (b *Board) Outcome(seq int64) (waiting, granted bool) {
	return b.Tasks.waitingRequester(seq) != nil, b.granted[seq]
}

// Withdraw records that an interrupted acquire gave up the request appended
// at seq. A request no longer waiting needs nothing.
func (b *Board) Withdraw(seq int64) []event.Event {
	t := b.Tasks.waitingRequester(seq)
	if t == nil {
		return nil
	}
	return t.event(event.ResourceWithdrawn, event.ResourceWithdrawnData{Resources: t.WaitingRequest.Resources, RequestSeq: seq})
}

// Reduce replays events into a Board. Event types it does not know are
// skipped, so logs written by later versions stay readable (§11.1).
func Reduce(events []event.Event) (*Board, error) {
	b := &Board{}
	for _, e := range events {
		if err := b.reduce(e); err != nil {
			return nil, err
		}
		b.LastSeq = e.Seq
	}
	return b, nil
}

func (b *Board) reduce(e event.Event) error {
	switch e.Type {
	case event.PlanApplied:
		var d event.PlanAppliedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		b.Tasks.replace(d.Plan)
		b.PlanSeq = e.Seq
		return nil
	case event.ProjectPaused:
		b.Paused = true
		return nil
	case event.ProjectResumed:
		b.Paused = false
		return nil
	}

	t := b.Tasks.Get(e.TaskID)
	if t == nil {
		// Only tasks that never started are deleted, and no task event names them.
		return nil
	}
	switch e.Type {
	case event.TaskStarted:
		var d event.TaskStartedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.begin(e.Attempt, d.TokenHash)
	case event.TaskRelaunched:
		t.relaunch()
	case event.TaskDone:
		t.finish(Done)
	case event.TaskFailed:
		var d event.TaskFailedData
		if len(e.Data) > 0 {
			if err := e.Decode(&d); err != nil {
				return err
			}
		}
		t.finish(Failed)
		t.ExitCode, t.Error = d.ExitCode, d.Error
	case event.TaskRetried:
		t.reset()
	case event.OutputsSet:
		var d event.OutputsSetData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.mergeOutputs(d.Outputs)
	case event.MilestoneReached:
		var d event.MilestoneReachedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.reach(d.Milestone)
	case event.ResourceRequested:
		var d event.ResourceRequestedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.WaitingRequest = &Request{Seq: e.Seq, TaskID: t.ID, Attempt: t.Attempt, Resources: d.Resources, Since: e.Time}
	case event.ResourceWithdrawn:
		var d event.ResourceWithdrawnData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.settle(d.RequestSeq)
	case event.ResourceGranted:
		var d event.ResourceGrantedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.settle(d.RequestSeq)
		t.addHoldings(d.Resources, e.Time)
		if b.granted == nil {
			b.granted = map[int64]bool{}
		}
		b.granted[d.RequestSeq] = true
	case event.ResourceReleased:
		var d event.ResourceReleasedData
		if err := e.Decode(&d); err != nil {
			return err
		}
		t.dropHoldings(d.Resources)
	}
	return nil
}
