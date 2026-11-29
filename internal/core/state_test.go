package core

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Guarantee 6: history keeps a finished task's state and outputs.
func TestReduceHistory(t *testing.T) {
	setRef := event.New(event.OutputsSet, "a", event.OutputsData{Outputs: map[string]string{"ref": "abc"}})
	s, _ := replay(t, applied(task("a"), task("b"), task("c")), started("a", 1), setRef, done("a"), applied(task("b")))

	a := s.Tasks.Get("a")
	if a == nil || a.InPlan || a.State != Done || a.Outputs["ref"] != "abc" {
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
	setRef := event.New(event.OutputsSet, "a", event.OutputsData{Outputs: map[string]string{"ref": "abc"}})
	tests := []struct {
		name           string
		events         []event.Event
		wantState      TaskState
		wantMilestones []string
		wantHoldings   int
		wantRef        string
	}{
		{
			name:           "relaunch keeps milestones and holdings",
			events:         []event.Event{started("a", 1), reached("a", "ready"), requested("a", "agents"), granted("a", 4, "agents"), relaunched("a", 1)},
			wantState:      Active,
			wantMilestones: []string{"ready"},
			wantHoldings:   1,
		},
		{
			name:           "finish releases holdings",
			events:         []event.Event{started("a", 1), reached("a", "ready"), requested("a", "agents"), granted("a", 4, "agents"), failed("a")},
			wantState:      Failed,
			wantMilestones: []string{"ready"},
		},
		{
			name:      "retry clears milestones but keeps outputs",
			events:    []event.Event{started("a", 1), setRef, reached("a", "ready"), failed("a"), retried("a")},
			wantState: Pending,
			wantRef:   "abc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, append([]event.Event{applied(task("a"))}, tt.events...)...)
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
	if _, err := Reduce([]event.Event{applied(task("a")), future}); err != nil {
		t.Errorf("Reduce with an unknown event type: %v", err)
	}
}

func TestStateRetry(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b")), started("a", 1), failed("a"), started("b", 1))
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
				t.Errorf("Retry = %v, want one event", decided(got))
			}
		})
	}
}

func TestStateHoldersAndRequests(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b"), task("c")), started("a", 1), started("b", 1), started("c", 1),
		requested("a", "agents"), granted("a", 5, "agents"), requested("c", "agents"), requested("b", "agents"))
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
	s, _ := replay(t, applied(task("a")))
	if _, err := s.Tasks.Lookup("a"); err != nil {
		t.Error(err)
	}
	if _, err := s.Tasks.Lookup("b"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Lookup of an unknown task = %v, want ErrNotFound", err)
	}
}

// Guarantee 4: a task starts only when its dependencies are satisfied, with
// max_speculation_depth applied, and the project is not paused.
func TestDecideStarts(t *testing.T) {
	paused := event.New(event.ProjectPaused, "", nil)
	resumed := event.New(event.ProjectResumed, "", nil)
	chain := applied(task("a"), task("b", onMilestone("a", "ready")), task("c", onMilestone("b", "ready")))
	tests := []struct {
		name     string
		maxDepth int
		events   []event.Event
		want     []string
	}{
		{
			name:   "independent tasks start at once",
			events: []event.Event{applied(task("a"), task("b"))},
			want:   []string{"task.started a", "task.started b"},
		},
		{
			name:   "paused project starts nothing",
			events: []event.Event{applied(task("a")), paused},
		},
		{
			name:   "resumed project starts again",
			events: []event.Event{applied(task("a")), paused, resumed},
			want:   []string{"task.started a"},
		},
		{
			name:   "waits for done dependency",
			events: []event.Event{applied(task("a"), task("b", onDone("a"))), started("a", 1), reached("a", "ready")},
		},
		{
			name:   "done dependency satisfied",
			events: []event.Event{applied(task("a"), task("b", onDone("a"))), started("a", 1), done("a")},
			want:   []string{"task.started b"},
		},
		{
			name:     "speculative start on milestone",
			maxDepth: 1,
			events:   []event.Event{applied(task("a"), task("b", onMilestone("a", "ready"))), started("a", 1), reached("a", "ready")},
			want:     []string{"task.started b"},
		},
		{
			name:     "other milestone does not satisfy",
			maxDepth: 1,
			events:   []event.Event{applied(task("a"), task("b", onMilestone("a", "ready"))), started("a", 1), reached("a", "merged")},
		},
		{
			name:     "depth 0 disables speculation",
			maxDepth: 0,
			events:   []event.Event{applied(task("a"), task("b", onMilestone("a", "ready"))), started("a", 1), reached("a", "ready")},
		},
		{
			name:     "chain deeper than the limit waits for done",
			maxDepth: 1,
			events:   []event.Event{chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready")},
		},
		{
			name:     "chain within a raised limit starts",
			maxDepth: 2,
			events:   []event.Event{chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready")},
			want:     []string{"task.started c"},
		},
		{
			name:     "chain shortens when the bottom is done",
			maxDepth: 1,
			events:   []event.Event{chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready"), done("a")},
			want:     []string{"task.started c"},
		},
		{
			name:   "milestone of a failed dependency does not satisfy",
			events: []event.Event{applied(task("a"), task("b", onMilestone("a", "ready"))), started("a", 1), reached("a", "ready"), failed("a")},
		},
		{
			name: "retry clears milestones",
			events: []event.Event{applied(task("a"), task("b", onMilestone("a", "ready"))),
				started("a", 1), reached("a", "ready"), failed("a"), retried("a")},
			want: []string{"task.started a"},
		},
		{
			name:   "failed task is not restarted",
			events: []event.Event{applied(task("a")), started("a", 1), failed("a")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, tt.events...)
			got := decided(s.Decide(cfg(tt.maxDepth), fixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDecideStartsNextAttemptWithNewToken(t *testing.T) {
	s, _ := replay(t, applied(task("a")), started("a", 1), failed("a"), retried("a"))
	got := s.Decide(cfg(1), fixedToken)
	if len(got) != 1 {
		t.Fatalf("Decide = %v, want one start", decided(got))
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
	s, _ := replay(t, applied(task("a"), task("b"), task("c")), started("a", 1), started("b", 1), done("b"))
	if got := decided(s.Relaunches()); !slices.Equal(got, []string{"task.relaunched a"}) {
		t.Errorf("Relaunches = %v", got)
	}
}

func TestBlockers(t *testing.T) {
	chain := applied(task("a"), task("b", onMilestone("a", "ready")), task("c", onMilestone("b", "ready"), onDone("a")))
	s, _ := replay(t, chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready"),
		event.New(event.ProjectPaused, "", nil))
	got := s.Blockers(cfg(1), s.Tasks.Get("c"))
	want := []Wait{
		{Kind: WaitPaused},
		{Kind: WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: WaitDone, TaskID: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Blockers = %v, want %v", got, want)
	}
}

func TestStateWaitingFor(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b", onDone("a"))), started("a", 1), requested("a", "agents"))
	if got := s.WaitingFor(cfg(1), s.Tasks.Get("a")); !reflect.DeepEqual(got, []Wait{{Kind: WaitResource, Resources: []string{"agents"}}}) {
		t.Errorf("WaitingFor(active a) = %v", got)
	}
	if got := s.WaitingFor(cfg(1), s.Tasks.Get("b")); !reflect.DeepEqual(got, []Wait{{Kind: WaitDone, TaskID: "a"}}) {
		t.Errorf("WaitingFor(pending b) = %v", got)
	}
}

func TestStateApply(t *testing.T) {
	s, _ := replay(t, applied(task("a")))
	base, stale := int64(1), int64(0)
	p := plan.Plan{Tasks: []plan.Task{task("a"), task("b")}}
	if _, _, err := s.Apply(p, ApplyOptions{Base: &stale}); err == nil {
		t.Error("apply with a stale --base accepted")
	}
	changes, events, err := s.Apply(p, ApplyOptions{Base: &base})
	if err != nil || len(changes) != 1 || len(events) != 1 || events[0].Type != event.PlanApplied {
		t.Errorf("Apply = %v, %v, %v; want one change and one plan.applied", changes, decided(events), err)
	}
}
