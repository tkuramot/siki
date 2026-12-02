package coretest

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
)

func TestReplay(t *testing.T) {
	b, events := Replay(t, Applied(Task("a"), Task("b", OnMilestone("a", "ready"))), Started("a", 1), Reached("a", "ready"))
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Errorf("event %d has seq %d", i, e.Seq)
		}
	}
	a := b.Tasks.Get("a")
	if a.TokenHash != event.HashToken(Token("a", 1)) || !slices.Equal(a.Milestones, []string{"ready"}) {
		t.Errorf("a = %+v", a)
	}
	if got := TypesAndTaskIDs(b.Decide(Declarations(1), FixedToken)); !slices.Equal(got, []string{"task.started b"}) {
		t.Errorf("Decide = %v", got)
	}
}
