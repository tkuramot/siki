package core_test

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
)

func TestQueueOutcome(t *testing.T) {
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
			s, _ := coretest.Replay(t, append(slices.Clone(base), tt.more...)...)
			waiting, granted := s.Queue.Outcome(3)
			if waiting != tt.wantWaiting || granted != tt.wantGranted {
				t.Errorf("Outcome = %v, %v; want %v, %v", waiting, granted, tt.wantWaiting, tt.wantGranted)
			}
		})
	}
}

func TestQueueWithdraw(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Requested("a", "agents"))
	got := s.Queue.Withdraw(3)
	if !slices.Equal(coretest.TypesAndTaskIDs(got), []string{"resource.withdrawn a"}) || got[0].Attempt != 1 {
		t.Errorf("Withdraw of a waiting request = %v", got)
	}
	if got := s.Queue.Withdraw(99); got != nil {
		t.Errorf("Withdraw of no request = %v, want nothing", coretest.TypesAndTaskIDs(got))
	}
}
