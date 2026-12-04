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
			// Loaded last, so the seqs above stay as written.
			b, _ := coretest.Replay(t, append(slices.Clone(tt.events), coretest.Loaded(coretest.Declarations(tt.maxDepth))...)...)
			got := coretest.TypesAndTaskIDs(b.Decide(coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDecideStartsNextAttemptWithNewToken(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Failed("a"), coretest.Retried("a"))
	got := b.Decide(coretest.FixedToken)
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
// at once or not at all, and earlier requests go first.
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
			name:   "arrival order wins over plan order",
			events: all(coretest.Requested("c", "agents"), coretest.Requested("a", "agents")),
			want:   []string{"resource.granted c"},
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
			b, _ := coretest.Replay(t, append(slices.Clone(tt.events), coretest.Loaded(c)...)...)
			got := coretest.TypesAndTaskIDs(b.Decide(coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

// Guarantee 3 with reserved units: only high-priority tasks take them, and
// their requests go first (§4.4, D23).
func TestDecideGrantsByPriority(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 2, Reserved: 1})
	high := func(id string) plan.Task { return plan.Task{ID: id, Priority: plan.High} }
	// The first request below gets seq 5.
	all := func(events ...event.Event) []event.Event {
		return append([]event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b"), high("h")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Started("h", 1)}, events...)
	}
	tests := []struct {
		name   string
		events []event.Event
		want   []string
	}{
		{
			name:   "a normal task does not take a reserved unit",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("b", "agents")),
		},
		{
			name:   "a high task takes a reserved unit",
			events: all(coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("h", "agents")),
			want:   []string{"resource.granted h"},
		},
		{
			name:   "a high task goes first",
			events: all(coretest.Requested("b", "agents"), coretest.Requested("h", "agents")),
			want:   []string{"resource.granted h"},
		},
		{
			name: "a priority applied while waiting reorders the request",
			events: all(coretest.Requested("a", "agents"), coretest.Requested("b", "agents"),
				coretest.Applied(coretest.Task("a"), high("b"), high("h"))),
			want: []string{"resource.granted b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, append(slices.Clone(tt.events), coretest.Loaded(c)...)...)
			got := coretest.TypesAndTaskIDs(b.Decide(coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

// A log of format 1 has no priority or reserved units: tasks are normal and
// nothing is reserved (§5.1).
func TestReduceFormat1Defaults(t *testing.T) {
	b, err := core.Reduce([]event.Event{
		{Seq: 1, Format: 1, Type: event.PlanApplied, Data: []byte(`{"plan":{"tasks":[{"id":"a","title":"","deps":[],"vars":{}}]}}`)},
		{Seq: 2, Format: 1, Type: event.ResourceDeclared, Data: []byte(`{"resources":[{"name":"agents","capacity":2}]}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Tasks.Get("a").Priority; got != plan.Normal {
		t.Errorf("priority = %q, want normal", got)
	}
	if got := b.Declared.Bound("agents", false); got != 2 {
		t.Errorf("bound for a normal task = %d, want 2", got)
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
	got := b.Blockers(b.Tasks.Get("c"))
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
	if got := b.Waits(b.Tasks.Get("a")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitResource, Resources: []string{"agents"}}}) {
		t.Errorf("Waits(active a) = %v", got)
	}
	if got := b.Waits(b.Tasks.Get("b")); !reflect.DeepEqual(got, []core.Wait{{Kind: core.WaitDepDone, TaskID: "a"}}) {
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
			events: append(coretest.Loaded(c), coretest.Applied(coretest.Task("a")), coretest.Started("a", 2), coretest.Requested("a", "agents")),
			decide: func(b *core.Board) []event.Event { return b.Decide(coretest.FixedToken) },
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

// The declarations in effect are the last ones loaded; a log without any
// declares nothing and has the default limits (§5.3, D22).
func TestReduceDeclarations(t *testing.T) {
	b, _ := coretest.Replay(t)
	if want := (config.Declarations{Limits: config.DefaultLimits()}); !reflect.DeepEqual(b.Declared, want) {
		t.Errorf("Declared of an empty log = %+v, want %+v", b.Declared, want)
	}
	agents := config.Resource{Name: "agents", Capacity: 2}
	b, _ = coretest.Replay(t,
		coretest.MilestonesDeclared("ready"),
		coretest.ResourcesDeclared(agents),
		coretest.LimitsSet(3),
		coretest.MilestonesDeclared("ready", "merged"),
	)
	want := config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{agents}, Limits: config.Limits{SpeculationDepth: 3}}
	if !reflect.DeepEqual(b.Declared, want) {
		t.Errorf("Declared = %+v, want %+v", b.Declared, want)
	}
}

func TestBoardLoad(t *testing.T) {
	a := config.Resource{Name: "a", Capacity: 1}
	bRes := config.Resource{Name: "b", Capacity: 1}
	loaded := []event.Event{
		coretest.MilestonesDeclared("ready", "merged"),
		coretest.ResourcesDeclared(a, bRes),
	}
	all := func(events ...event.Event) []event.Event { return append(slices.Clone(loaded), events...) }
	// seq 3: plan.applied; x depends on ready of w, and z is history that depended on merged.
	planned := all(
		coretest.Applied(coretest.Task("w"), coretest.Task("x", coretest.OnMilestone("w", "ready")), coretest.Task("z", coretest.OnMilestone("w", "merged"))),
		coretest.Started("z", 1), coretest.Done("z"),
		coretest.Applied(coretest.Task("w"), coretest.Task("x", coretest.OnMilestone("w", "ready"))),
		coretest.Started("w", 1), // seq 7
	)
	tests := []struct {
		name     string
		events   []event.Event
		load     config.Declarations
		wantKeys []string
		wantErr  bool
	}{
		{name: "nothing to load into an empty log", load: config.Declarations{Limits: config.DefaultLimits()}},
		{name: "first load", load: config.Declarations{Milestones: []string{"ready"}, Limits: config.Limits{SpeculationDepth: 2}}, wantKeys: []string{"milestones", "limits"}},
		{name: "unchanged", events: loaded, load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}},
		{name: "milestones reordered", events: loaded, load: config.Declarations{Milestones: []string{"merged", "ready"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}, wantKeys: []string{"milestones"}},
		{name: "drop a milestone the plan names", events: planned, load: config.Declarations{Milestones: []string{"merged"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}, wantErr: true},
		{name: "drop a milestone a done task in the plan names", events: all(coretest.Applied(coretest.Task("w"), coretest.Task("x", coretest.OnMilestone("w", "merged"))),
			coretest.Started("w", 1), coretest.Done("w"), coretest.Started("x", 1), coretest.Done("x")),
			load: config.Declarations{Milestones: []string{"ready"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}, wantErr: true},
		{name: "drop a milestone only history names", events: planned, load: config.Declarations{Milestones: []string{"ready"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}, wantKeys: []string{"milestones"}},
		{name: "drop a held resource", events: all(coretest.Applied(coretest.Task("w")), coretest.Started("w", 1), coretest.Requested("w", "b"), coretest.Granted("w", 5, "b")),
			load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{a}, Limits: config.DefaultLimits()}, wantKeys: []string{"resources"}},
		{name: "drop a requested resource", events: all(coretest.Applied(coretest.Task("w")), coretest.Started("w", 1), coretest.Requested("w", "b")),
			load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{a}, Limits: config.DefaultLimits()}, wantErr: true},
		{name: "lower a capacity below its holders", events: all(coretest.ResourcesDeclared(config.Resource{Name: "a", Capacity: 2}, bRes), coretest.Applied(coretest.Task("v"), coretest.Task("w")),
			coretest.Started("v", 1), coretest.Requested("v", "a"), coretest.Granted("v", 6, "a"), coretest.Started("w", 1), coretest.Requested("w", "a"), coretest.Granted("w", 9, "a")),
			load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{a, bRes}, Limits: config.DefaultLimits()}, wantKeys: []string{"resources"}},
		{name: "reorder that no waiting request breaks", events: all(coretest.Applied(coretest.Task("w")), coretest.Started("w", 1), coretest.Requested("w", "a"), coretest.Granted("w", 5, "a")),
			load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{bRes, a}, Limits: config.DefaultLimits()}, wantKeys: []string{"resources"}},
		{name: "limits", events: loaded, load: config.Declarations{Milestones: []string{"ready", "merged"}, Resources: []config.Resource{a, bRes}, Limits: config.Limits{SpeculationDepth: 0}}, wantKeys: []string{"limits"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, slices.Clone(tt.events)...)
			keys, events, err := b.Load(tt.load)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(keys, tt.wantKeys) || len(events) != len(tt.wantKeys) {
				t.Fatalf("Load = %v, %v; want keys %v", keys, coretest.TypesAndTaskIDs(events), tt.wantKeys)
			}
			// Replaying the events makes the loaded declarations those in effect.
			if err == nil {
				b, _ = coretest.Replay(t, append(slices.Clone(tt.events), events...)...)
				if keys := tt.load.ChangedKeys(&b.Declared); len(keys) > 0 {
					t.Errorf("after replay, %v still differ", keys)
				}
			}
		})
	}
}

// Guarantee 3: a load cannot reorder resources under a waiting request, so a
// cycle of waits stays impossible (§4.4).
func TestBoardLoadKeepsDeclarationOrder(t *testing.T) {
	a := config.Resource{Name: "a", Capacity: 1}
	bRes := config.Resource{Name: "b", Capacity: 1}
	b, _ := coretest.Replay(t,
		coretest.ResourcesDeclared(a, bRes),
		coretest.Applied(coretest.Task("t1"), coretest.Task("t2")),
		coretest.Started("t1", 1),
		coretest.Requested("t1", "a"), // seq 4
		coretest.Granted("t1", 4, "a"),
		coretest.Started("t2", 1),
		coretest.Requested("t2", "b"), // seq 7
		coretest.Granted("t2", 7, "b"),
		coretest.Requested("t1", "b"), // t1 holds a and waits for b, declared after it
	)
	// Were b declared first, t2 could request a while holding b, and both would wait forever.
	if _, _, err := b.Load(config.Declarations{Resources: []config.Resource{bRes, a}, Limits: config.DefaultLimits()}); err == nil {
		t.Fatal("load of an order that t1's waiting request breaks succeeded")
	}
}

// A limit that limits.set leaves out has its default (§11.1).
func TestReduceLimitsSetDefaults(t *testing.T) {
	for _, data := range []string{`{}`, `{"limits":null}`, `{"limits":{}}`} {
		e := event.Event{Type: event.LimitsSet, Data: []byte(data)}
		b, _ := coretest.Replay(t, e)
		if b.Declared.Limits != config.DefaultLimits() {
			t.Errorf("limits after limits.set %s = %+v, want the defaults", data, b.Declared.Limits)
		}
	}
}

// run decides from the declarations in effect, so a load takes effect at its
// next decision, without a restart (D22).
func TestDecideAfterLoad(t *testing.T) {
	one := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 1})
	two := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 2})
	events := append(coretest.Loaded(one),
		coretest.Applied(coretest.Task("a"), coretest.Task("b")),
		coretest.Started("a", 1), coretest.Started("b", 1),
		coretest.Requested("a", "agents"), // seq 7
		coretest.Granted("a", 7, "agents"),
		coretest.Requested("b", "agents"),
	)
	b, _ := coretest.Replay(t, slices.Clone(events)...)
	if got := b.Decide(coretest.FixedToken); len(got) != 0 {
		t.Fatalf("Decide at capacity 1 = %v, want nothing", coretest.TypesAndTaskIDs(got))
	}
	b, _ = coretest.Replay(t, append(events, coretest.ResourcesDeclared(two.Resources...))...)
	if got := coretest.TypesAndTaskIDs(b.Decide(coretest.FixedToken)); !slices.Equal(got, []string{"resource.granted b"}) {
		t.Errorf("Decide after raising the capacity = %v, want b granted", got)
	}
}
