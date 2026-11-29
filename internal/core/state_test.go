package core

import (
	"errors"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
)

// Guarantee 6: history keeps a finished task's state and outputs.
func TestReduceHistory(t *testing.T) {
	setRef := event.New(event.OutputsSet, "a", event.OutputsData{Outputs: map[string]string{"ref": "abc"}})
	s, _ := replay(t, applied(task("a"), task("b"), task("c")), started("a", 1), setRef, done("a"), applied(task("b")))

	a := s.Task("a")
	if a == nil || a.InPlan || a.State != Done || a.Outputs["ref"] != "abc" {
		t.Fatalf("history task = %+v, want done with outputs, out of the plan", a)
	}
	if s.Task("c") != nil {
		t.Error("a task that never started was kept after removal")
	}
	var order []string
	for _, t := range s.Tasks {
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
			a := s.Task("a")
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
	if got := s.Holders("agents"); len(got) != 1 || got[0].TaskID != "a" || got[0].Attempt != 1 {
		t.Errorf("Holders = %+v", got)
	}
	var waiters []string
	for _, r := range s.RequestsFor("agents") {
		waiters = append(waiters, r.TaskID)
	}
	if !slices.Equal(waiters, []string{"b", "c"}) {
		t.Errorf("RequestsFor = %v, want plan order", waiters)
	}
	if got := s.RequestsOf("c"); len(got) != 1 || got[0].Seq != 7 {
		t.Errorf("RequestsOf(c) = %+v", got)
	}
	if got := s.RequestsOf("a"); len(got) != 0 {
		t.Errorf("RequestsOf(a) = %+v, want none", got)
	}
}

func TestStateLookup(t *testing.T) {
	s, _ := replay(t, applied(task("a")))
	if _, err := s.Lookup("a"); err != nil {
		t.Error(err)
	}
	if _, err := s.Lookup("b"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Lookup of an unknown task = %v, want ErrNotFound", err)
	}
}
