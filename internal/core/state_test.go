package core_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Guarantee 6: history keeps a finished task's state and outputs.
func TestReduceHistory(t *testing.T) {
	setRef := coretest.OutputsSet("a", map[string]string{"ref": "abc"})
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), setRef, coretest.Done("a"), coretest.Applied(coretest.Task("b")))

	a := s.Tasks.Get("a")
	if a == nil || a.InPlan || a.State != core.Done || a.Outputs["ref"] != "abc" {
		t.Fatalf("history task = %+v, want done with outputs, out of the plan", a)
	}
	if s.Tasks.Get("c") != nil {
		t.Error("a task that never started was kept after removal")
	}
	var order []string
	for _, t := range s.Tasks.All() {
		order = append(order, t.ID)
	}
	if !slices.Equal(order, []string{"b", "a"}) {
		t.Errorf("task order = %v, want plan first, history last", order)
	}
}

func TestReduceAttempt(t *testing.T) {
	setRef := coretest.OutputsSet("a", map[string]string{"ref": "abc"})
	tests := []struct {
		name           string
		events         []event.Event
		wantState      core.TaskState
		wantMilestones []string
		wantHoldings   int
		wantRef        string
	}{
		{
			name:           "relaunch keeps milestones and holdings",
			events:         []event.Event{coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Requested("a", "agents"), coretest.Granted("a", 4, "agents"), coretest.Relaunched("a", 1)},
			wantState:      core.Active,
			wantMilestones: []string{"ready"},
			wantHoldings:   1,
		},
		{
			name:           "finish releases holdings",
			events:         []event.Event{coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Requested("a", "agents"), coretest.Granted("a", 4, "agents"), coretest.Failed("a")},
			wantState:      core.Failed,
			wantMilestones: []string{"ready"},
		},
		{
			name:      "retry clears milestones but keeps outputs",
			events:    []event.Event{coretest.Started("a", 1), setRef, coretest.Reached("a", "ready"), coretest.Failed("a"), coretest.Retried("a")},
			wantState: core.Pending,
			wantRef:   "abc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := coretest.Replay(t, append([]event.Event{coretest.Applied(coretest.Task("a"))}, tt.events...)...)
			a := s.Tasks.Get("a")
			if a.State != tt.wantState || !slices.Equal(a.Milestones, tt.wantMilestones) || len(a.Holdings) != tt.wantHoldings {
				t.Errorf("task = %s %v %v; want %s %v with %d holdings",
					a.State, a.Milestones, a.Holdings, tt.wantState, tt.wantMilestones, tt.wantHoldings)
			}
			if a.Outputs["ref"] != tt.wantRef {
				t.Errorf("outputs.ref = %q, want %q", a.Outputs["ref"], tt.wantRef)
			}
		})
	}
}

func TestReduceSkipsUnknownEventTypes(t *testing.T) {
	future := event.New("task.canceled", "a", map[string]string{"reason": "x"})
	if _, err := core.Reduce([]event.Event{coretest.Applied(coretest.Task("a")), future}); err != nil {
		t.Errorf("Reduce with an unknown event type: %v", err)
	}
}

func TestStateRetry(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b")), coretest.Started("a", 1), coretest.Failed("a"), coretest.Started("b", 1))
	tests := []struct {
		name    string
		ids     []string
		wantErr bool
	}{
		{name: "failed task", ids: []string{"a"}},
		{name: "named twice", ids: []string{"a", "a"}},
		{name: "all or nothing", ids: []string{"a", "b"}, wantErr: true},
		{name: "unknown task", ids: []string{"x"}, wantErr: true},
		{name: "no task", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Retry(tt.ids)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Retry err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && len(got) != 1 {
				t.Errorf("Retry = %v, want one event", coretest.Decided(got))
			}
		})
	}
}

func TestStateHoldersAndRequests(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Started("c", 1),
		coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("c", "agents"), coretest.Requested("b", "agents"))
	if got := s.Tasks.Holders("agents"); len(got) != 1 || got[0].TaskID != "a" || got[0].Attempt != 1 {
		t.Errorf("Holders = %+v", got)
	}
	var waiters []string
	for _, r := range s.Queue.For("agents", &s.Tasks) {
		waiters = append(waiters, r.TaskID)
	}
	if !slices.Equal(waiters, []string{"b", "c"}) {
		t.Errorf("RequestsFor = %v, want plan order", waiters)
	}
	if got := s.Queue.Of("c"); len(got) != 1 || got[0].Seq != 7 {
		t.Errorf("RequestsOf(c) = %+v", got)
	}
	if got := s.Queue.Of("a"); len(got) != 0 {
		t.Errorf("RequestsOf(a) = %+v, want none", got)
	}
}

func TestStateLookup(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")))
	if _, err := s.Tasks.Lookup("a"); err != nil {
		t.Error(err)
	}
	if _, err := s.Tasks.Lookup("b"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Lookup of an unknown task = %v, want ErrNotFound", err)
	}
}

// Guarantee 4: a task starts only when its dependencies are satisfied, with
// max_speculation_depth applied, and the project is not paused.
func TestDecideStarts(t *testing.T) {
	paused := coretest.Paused()
	resumed := coretest.Resumed()
	chain := coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready")), coretest.Task("c", coretest.OnMilestone("b", "ready")))
	tests := []struct {
		name     string
		maxDepth int
		events   []event.Event
		want     []string
	}{
		{
			name:   "independent tasks start at once",
			events: []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b"))},
			want:   []string{"task.started a", "task.started b"},
		},
		{
			name:   "paused project starts nothing",
			events: []event.Event{coretest.Applied(coretest.Task("a")), paused},
		},
		{
			name:   "resumed project starts again",
			events: []event.Event{coretest.Applied(coretest.Task("a")), paused, resumed},
			want:   []string{"task.started a"},
		},
		{
			name:   "waits for done dependency",
			events: []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnDone("a"))), coretest.Started("a", 1), coretest.Reached("a", "ready")},
		},
		{
			name:   "done dependency satisfied",
			events: []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnDone("a"))), coretest.Started("a", 1), coretest.Done("a")},
			want:   []string{"task.started b"},
		},
		{
			name:     "speculative start on milestone",
			maxDepth: 1,
			events:   []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"))), coretest.Started("a", 1), coretest.Reached("a", "ready")},
			want:     []string{"task.started b"},
		},
		{
			name:     "other milestone does not satisfy",
			maxDepth: 1,
			events:   []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"))), coretest.Started("a", 1), coretest.Reached("a", "merged")},
		},
		{
			name:     "depth 0 disables speculation",
			maxDepth: 0,
			events:   []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"))), coretest.Started("a", 1), coretest.Reached("a", "ready")},
		},
		{
			name:     "chain deeper than the limit waits for done",
			maxDepth: 1,
			events:   []event.Event{chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready")},
		},
		{
			name:     "chain within a raised limit starts",
			maxDepth: 2,
			events:   []event.Event{chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready")},
			want:     []string{"task.started c"},
		},
		{
			name:     "chain shortens when the bottom is done",
			maxDepth: 1,
			events:   []event.Event{chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready"), coretest.Done("a")},
			want:     []string{"task.started c"},
		},
		{
			name:   "milestone of a failed dependency does not satisfy",
			events: []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"))), coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Failed("a")},
		},
		{
			name: "retry clears milestones",
			events: []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"))),
				coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Failed("a"), coretest.Retried("a")},
			want: []string{"task.started a"},
		},
		{
			name:   "failed task is not restarted",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Failed("a")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := coretest.Replay(t, tt.events...)
			got := coretest.Decided(s.Decide(coretest.Config(tt.maxDepth), coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDecideStartsNextAttemptWithNewToken(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Failed("a"), coretest.Retried("a"))
	got := s.Decide(coretest.Config(1), coretest.FixedToken)
	if len(got) != 1 {
		t.Fatalf("Decide = %v, want one start", coretest.Decided(got))
	}
	var d event.StartedData
	if err := got[0].Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d.Attempt != 2 || d.Token != "new-token" {
		t.Errorf("started %+v, want attempt 2 with the new token", d)
	}
}

// Guarantee 2: on start, run relaunches every active task and starts nothing
// beside it.
func TestRelaunches(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Done("b"))
	if got := coretest.Decided(s.Relaunches()); !slices.Equal(got, []string{"task.relaunched a"}) {
		t.Errorf("Relaunches = %v", got)
	}
}

func TestBlockers(t *testing.T) {
	chain := coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready")), coretest.Task("c", coretest.OnMilestone("b", "ready"), coretest.OnDone("a")))
	s, _ := coretest.Replay(t, chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready"),
		coretest.Paused())
	got := s.Blockers(coretest.Config(1), s.Tasks.Get("c"))
	want := []core.Wait{
		{Kind: core.WaitPaused},
		{Kind: core.WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: core.WaitDone, TaskID: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Blockers = %v, want %v", got, want)
	}
}

func TestStateWaitingFor(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnDone("a"))), coretest.Started("a", 1), coretest.Requested("a", "agents"))
	if got := s.WaitingFor(coretest.Config(1), s.Tasks.Get("a")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitResource, Resources: []string{"agents"}}}) {
		t.Errorf("WaitingFor(active a) = %v", got)
	}
	if got := s.WaitingFor(coretest.Config(1), s.Tasks.Get("b")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitDone, TaskID: "a"}}) {
		t.Errorf("WaitingFor(pending b) = %v", got)
	}
}

func TestStateApply(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")))
	base, stale := int64(1), int64(0)
	p := plan.Plan{Tasks: []plan.Task{coretest.Task("a"), coretest.Task("b")}}
	if _, _, err := s.Apply(p, core.ApplyOptions{Base: &stale}); err == nil {
		t.Error("apply with a stale --base accepted")
	}
	changes, events, err := s.Apply(p, core.ApplyOptions{Base: &base})
	if err != nil || len(changes) != 1 || len(events) != 1 || events[0].Type != event.PlanApplied {
		t.Errorf("Apply = %v, %v, %v; want one change and one plan.applied", changes, coretest.Decided(events), err)
	}
}
