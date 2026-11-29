package core

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
)

func TestBlockers(t *testing.T) {
	chain := applied(task("a"), task("b", onMilestone("a", "ready")), task("c", onMilestone("b", "ready"), onDone("a")))
	s, _ := replay(t, chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready"),
		event.New(event.ProjectPaused, "", nil))
	got := s.Blockers(cfg(1), s.Task("c"))
	want := []Wait{
		{Kind: WaitPaused},
		{Kind: WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: WaitDone, TaskID: "a"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Blockers = %v, want %v", got, want)
	}
}

func TestWaitString(t *testing.T) {
	tests := []struct {
		w    Wait
		want string
	}{
		{Wait{Kind: WaitPaused}, "project paused"},
		{Wait{Kind: WaitDone, TaskID: "a"}, "waits for a to be done"},
		{Wait{Kind: WaitMilestone, TaskID: "a", Milestone: "ready"}, "waits for a to reach ready"},
		{Wait{Kind: WaitDepth, TaskID: "a", Milestone: "ready", Depth: 2}, "waits for a to be done (speculation depth 2)"},
	}
	for _, tt := range tests {
		if got := tt.w.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.w, got, tt.want)
		}
	}
}
