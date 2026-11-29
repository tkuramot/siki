package core_test

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
)

// Guarantee 3: capacity is respected, a multi-resource request is granted all
// at once or not at all, and earlier tasks in the plan go first.
func TestQueueGrants(t *testing.T) {
	c := coretest.Config(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 1})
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
			s, _ := coretest.Replay(t, tt.events...)
			got := coretest.Decided(s.Decide(c, coretest.FixedToken))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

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
	if !slices.Equal(coretest.Decided(got), []string{"resource.withdrawn a"}) || got[0].Attempt != 1 {
		t.Errorf("Withdraw of a waiting request = %v", got)
	}
	if got := s.Queue.Withdraw(99); got != nil {
		t.Errorf("Withdraw of no request = %v, want nothing", coretest.Decided(got))
	}
}

func TestQueueInGrantOrder(t *testing.T) {
	s, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b")), coretest.Started("a", 1), coretest.Started("b", 1),
		coretest.Requested("b", "agents"), coretest.Requested("a", "agents"), coretest.Requested("b", "staging"))
	var got []int64
	for _, r := range s.Queue.InGrantOrder(&s.Tasks) {
		got = append(got, r.Seq)
	}
	if want := []int64{5, 4, 6}; !slices.Equal(got, want) {
		t.Errorf("grant order = %v, want %v", got, want)
	}
}
