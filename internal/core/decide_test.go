package core

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
)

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
