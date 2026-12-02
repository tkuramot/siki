package core_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Guarantee 6: history keeps a finished task's state and outputs.
func TestReduceHistory(t *testing.T) {
	setRef := coretest.OutputsSet("a", map[string]string{"ref": "abc"})
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), setRef, coretest.Done("a"), coretest.Applied(coretest.Task("b")))

	a := b.Tasks.Get("a")
	if a == nil || a.InPlan || a.State != core.Done || a.Outputs["ref"] != "abc" {
		t.Fatalf("history task = %+v, want done with outputs, out of the plan", a)
	}
	if b.Tasks.Get("c") != nil {
		t.Error("a task that never started was kept after removal")
	}
	var order []string
	for _, t := range b.Tasks.All() {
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
		wantWaiting    bool
		wantRef        string
		wantError      string
	}{
		{
			name:           "relaunch keeps milestones and holdings",
			events:         []event.Event{coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Requested("a", "agents"), coretest.Granted("a", 4, "agents"), coretest.Relaunched("a", 1)},
			wantState:      core.Active,
			wantMilestones: []string{"ready"},
			wantHoldings:   1,
		},
		{
			name:         "a second request waits beside the holdings",
			events:       []event.Event{coretest.Started("a", 1), coretest.Requested("a", "agents"), coretest.Granted("a", 3, "agents"), coretest.Requested("a", "staging")},
			wantState:    core.Active,
			wantHoldings: 1,
			wantWaiting:  true,
		},
		{
			name:         "relaunch drops the waiting request but keeps holdings",
			events:       []event.Event{coretest.Started("a", 1), coretest.Requested("a", "agents"), coretest.Granted("a", 3, "agents"), coretest.Requested("a", "staging"), coretest.Relaunched("a", 1)},
			wantState:    core.Active,
			wantHoldings: 1,
		},
		{
			name:           "finish releases holdings",
			events:         []event.Event{coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Requested("a", "agents"), coretest.Granted("a", 4, "agents"), coretest.Failed("a")},
			wantState:      core.Failed,
			wantMilestones: []string{"ready"},
			wantError:      "signal: killed",
		},
		{
			name:      "retry clears milestones but keeps outputs",
			events:    []event.Event{coretest.Started("a", 1), setRef, coretest.Reached("a", "ready"), coretest.Failed("a"), coretest.Retried("a")},
			wantState: core.Pending,
			wantRef:   "abc",
			wantError: "signal: killed",
		},
		{
			name:      "a new attempt clears the failure",
			events:    []event.Event{coretest.Started("a", 1), coretest.Failed("a"), coretest.Retried("a"), coretest.Started("a", 2)},
			wantState: core.Active,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, append([]event.Event{coretest.Applied(coretest.Task("a"))}, tt.events...)...)
			a := b.Tasks.Get("a")
			if a.State != tt.wantState || !slices.Equal(a.Milestones, tt.wantMilestones) || len(a.Holdings) != tt.wantHoldings {
				t.Errorf("task = %s %v %v; want %s %v with %d holdings",
					a.State, a.Milestones, a.Holdings, tt.wantState, tt.wantMilestones, tt.wantHoldings)
			}
			if (a.WaitingRequest != nil) != tt.wantWaiting {
				t.Errorf("waiting request = %+v, want waiting %v", a.WaitingRequest, tt.wantWaiting)
			}
			if a.Outputs["ref"] != tt.wantRef {
				t.Errorf("outputs.ref = %q, want %q", a.Outputs["ref"], tt.wantRef)
			}
			if a.Error != tt.wantError {
				t.Errorf("error = %q, want %q", a.Error, tt.wantError)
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

func TestBoardRetry(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b")), coretest.Started("a", 1), coretest.Failed("a"), coretest.Started("b", 1))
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
			got, err := b.Retry(tt.ids)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Retry err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && len(got) != 1 {
				t.Errorf("Retry = %v, want one event", coretest.TypesAndTaskIDs(got))
			}
		})
	}
}

// Guarantee 4: a task starts only when its dependencies are satisfied, with
// limits.speculation_depth applied, and the project is not paused.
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
			b, _ := coretest.Replay(t, tt.events...)
			got := coretest.TypesAndTaskIDs(b.Decide(coretest.Declarations(tt.maxDepth), coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDecideStartsNextAttemptWithNewToken(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Failed("a"), coretest.Retried("a"))
	got := b.Decide(coretest.Declarations(1), coretest.FixedToken)
	if len(got) != 1 {
		t.Fatalf("Decide = %v, want one start", coretest.TypesAndTaskIDs(got))
	}
	var d event.TaskStartedData
	if err := got[0].Decode(&d); err != nil {
		t.Fatal(err)
	}
	if got[0].Attempt != 2 || d.TokenHash != event.HashToken("new-token") {
		t.Errorf("started attempt %d %+v, want attempt 2 with the new token", got[0].Attempt, d)
	}
}

// Guarantee 2: on start, run relaunches every active task and starts nothing
// beside it.
func TestDecideRelaunches(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Done("b"))
	if got := coretest.TypesAndTaskIDs(b.DecideRelaunches()); !slices.Equal(got, []string{"task.relaunched a"}) {
		t.Errorf("DecideRelaunches = %v", got)
	}
}

// Guarantee 3: capacity is respected, a multi-resource request is granted all
// at once or not at all, and earlier tasks in the plan go first.
func TestDecideGrants(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 1})
	// Every task is active, so Decide returns only grants. The first request below gets seq 5.
	all := func(events ...event.Event) []event.Event {
		return append([]event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Started("c", 1)}, events...)
	}
	tests := []struct {
		name   string
		events []event.Event
		want   []string
	}{
		{
			name:   "grants a free resource",
			events: all(coretest.Requested("a", "agents")),
			want:   []string{"resource.granted a"},
		},
		{
			name:   "capacity bounds holders",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("b", "agents")),
		},
		{
			name:   "plan order wins over arrival order",
			events: all(coretest.Requested("c", "agents"), coretest.Requested("a", "agents")),
			want:   []string{"resource.granted a"},
		},
		{
			name: "all or nothing, and a blocked request does not block later ones",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"),
				coretest.Requested("b", "agents", "staging"), coretest.Requested("c", "staging")),
			want: []string{"resource.granted c"},
		},
		{
			name:   "release frees a unit",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("b", "agents"), coretest.Released("a", "agents")),
			want:   []string{"resource.granted b"},
		},
		{
			name:   "finishing releases holdings",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("b", "agents"), coretest.Done("a")),
			want:   []string{"resource.granted b"},
		},
		{
			name:   "relaunch drops waiting requests",
			events: all(coretest.Requested("a", "agents"), coretest.Relaunched("a", 1)),
		},
		{
			name: "withdrawn request is not granted",
			events: all(coretest.Requested("a", "agents"),
				coretest.Withdrawn("a", 5, "agents")),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, tt.events...)
			got := coretest.TypesAndTaskIDs(b.Decide(c, coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBoardOutcome(t *testing.T) {
	base := []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Requested("a", "agents")} // request seq 3
	tests := []struct {
		name                     string
		more                     []event.Event
		wantWaiting, wantGranted bool
	}{
		{name: "waiting", wantWaiting: true},
		{name: "granted", more: []event.Event{coretest.Granted("a", 3, "agents")}, wantGranted: true},
		{name: "granted, then finished", more: []event.Event{coretest.Granted("a", 3, "agents"), coretest.Done("a")}, wantGranted: true},
		{name: "dropped by relaunch", more: []event.Event{coretest.Relaunched("a", 1)}},
		{name: "dropped by finish", more: []event.Event{coretest.Failed("a")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, append(slices.Clone(base), tt.more...)...)
			waiting, granted := b.Outcome(3)
			if waiting != tt.wantWaiting || granted != tt.wantGranted {
				t.Errorf("Outcome = %v, %v; want %v, %v", waiting, granted, tt.wantWaiting, tt.wantGranted)
			}
		})
	}
}

func TestBoardWithdraw(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Requested("a", "agents"))
	got := b.Withdraw(3)
	if !slices.Equal(coretest.TypesAndTaskIDs(got), []string{"resource.withdrawn a"}) || got[0].Attempt != 1 {
		t.Errorf("Withdraw of a waiting request = %v", got)
	}
	if got := b.Withdraw(99); got != nil {
		t.Errorf("Withdraw of no request = %v, want nothing", coretest.TypesAndTaskIDs(got))
	}
}

func TestBoardBlockers(t *testing.T) {
	chain := coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready")), coretest.Task("c", coretest.OnMilestone("b", "ready"), coretest.OnDone("a")))
	b, _ := coretest.Replay(t, chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready"),
		coretest.Paused())
	got := b.Blockers(coretest.Declarations(1), b.Tasks.Get("c"))
	want := []core.Wait{
		{Kind: core.WaitPaused},
		{Kind: core.WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: core.WaitDepDone, TaskID: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Blockers = %v, want %v", got, want)
	}
}

func TestBoardWaits(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnDone("a"))), coretest.Started("a", 1), coretest.Requested("a", "agents"))
	if got := b.Waits(coretest.Declarations(1), b.Tasks.Get("a")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitResource, Resources: []string{"agents"}}}) {
		t.Errorf("Waits(active a) = %v", got)
	}
	if got := b.Waits(coretest.Declarations(1), b.Tasks.Get("b")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitDepDone, TaskID: "a"}}) {
		t.Errorf("Waits(pending b) = %v", got)
	}
}

func TestBoardApply(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")))
	base, stale := int64(1), int64(0)
	p := plan.Plan{Tasks: []plan.Task{coretest.Task("a"), coretest.Task("b")}}
	if _, _, err := b.Apply(p, core.ApplyOptions{BaseSeq: &stale}); err == nil {
		t.Error("apply with a stale --base-seq accepted")
	}
	changes, events, err := b.Apply(p, core.ApplyOptions{BaseSeq: &base})
	if err != nil || len(changes) != 1 || len(events) != 1 || events[0].Type != event.PlanApplied {
		t.Errorf("Apply = %v, %v, %v; want one change and one plan.applied", changes, coretest.TypesAndTaskIDs(events), err)
	}
	// Unchanged: nothing to append, so plan_seq stays.
	changes, events, err = b.Apply(plan.Plan{Tasks: []plan.Task{coretest.Task("a")}}, core.ApplyOptions{BaseSeq: &base})
	if err != nil || len(changes) != 0 || len(events) != 0 {
		t.Errorf("unchanged Apply = %v, %v, %v; want nothing", changes, coretest.TypesAndTaskIDs(events), err)
	}
}

// Every task event names the attempt it belongs to, so a reader of the log can
// tell which attempt finished or was granted without replaying it (§5.1).
func TestTaskEventsCarryAttempt(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 1})
	exit1 := 1
	tests := []struct {
		name   string
		events []event.Event
		decide func(b *core.Board) []event.Event
	}{
		{
			name:   "relaunched",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 2)},
			decide: func(b *core.Board) []event.Event { return b.DecideRelaunches() },
		},
		{
			name:   "granted",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 2), coretest.Requested("a", "agents")},
			decide: func(b *core.Board) []event.Event { return b.Decide(c, coretest.FixedToken) },
		},
		{
			name:   "done",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 2)},
			decide: func(b *core.Board) []event.Event { return b.Tasks.Get("a").DecideExit(2, new(int), "") },
		},
		{
			name:   "failed",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 2)},
			decide: func(b *core.Board) []event.Event { return b.Tasks.Get("a").DecideExit(2, &exit1, "") },
		},
		{
			name:   "retried",
			events: []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 2), coretest.Failed("a")},
			decide: func(b *core.Board) []event.Event {
				events, err := b.Retry([]string{"a"})
				if err != nil {
					t.Fatal(err)
				}
				return events
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, tt.events...)
			got := tt.decide(b)
			if len(got) != 1 || got[0].Attempt != 2 {
				t.Errorf("events = %+v, want one with attempt 2", got)
			}
		})
	}
}
