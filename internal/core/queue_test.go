package core

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
)

// Guarantee 3: capacity is respected, a multi-resource request is granted all
// at once or not at all, and earlier tasks in the plan go first.
func TestQueueGrants(t *testing.T) {
	c := cfg(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 1})
	// The first request below gets seq 5.
	all := func(events ...event.Event) []event.Event {
		return append([]event.Event{applied(task("a"), task("b"), task("c")), started("a", 1), started("b", 1), started("c", 1)}, events...)
	}
	tests := []struct {
		name   string
		events []event.Event
		want   []string
	}{
		{
			name:   "grants a free resource",
			events: all(requested("a", "agents")),
			want:   []string{"resource.granted a"},
		},
		{
			name:   "capacity bounds holders",
			events: all(requested("a", "agents"), granted("a", 5, "agents"), requested("b", "agents")),
		},
		{
			name:   "plan order wins over arrival order",
			events: all(requested("c", "agents"), requested("a", "agents")),
			want:   []string{"resource.granted a"},
		},
		{
			name: "all or nothing, and a blocked request does not block later ones",
			events: all(requested("a", "agents"), granted("a", 5, "agents"),
				requested("b", "agents", "staging"), requested("c", "staging")),
			want: []string{"resource.granted c"},
		},
		{
			name:   "release frees a unit",
			events: all(requested("a", "agents"), granted("a", 5, "agents"), requested("b", "agents"), released("a", "agents")),
			want:   []string{"resource.granted b"},
		},
		{
			name:   "finishing releases holdings",
			events: all(requested("a", "agents"), granted("a", 5, "agents"), requested("b", "agents"), done("a")),
			want:   []string{"resource.granted b"},
		},
		{
			name:   "relaunch drops waiting requests",
			events: all(requested("a", "agents"), relaunched("a", 1)),
		},
		{
			name: "withdrawn request is not granted",
			events: all(requested("a", "agents"),
				event.New(event.ResourceWithdrawn, "a", event.ResourcesData{Resources: []string{"agents"}, RequestSeq: 5})),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, tt.events...)
			got := decided(s.Queue.grants(c, &s.Tasks))
			if !slices.Equal(got, tt.want) {
				t.Errorf("grants = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestQueueOutcome(t *testing.T) {
	base := []event.Event{applied(task("a")), started("a", 1), requested("a", "agents")} // request seq 3
	tests := []struct {
		name                     string
		more                     []event.Event
		wantWaiting, wantGranted bool
	}{
		{name: "waiting", wantWaiting: true},
		{name: "granted", more: []event.Event{granted("a", 3, "agents")}, wantGranted: true},
		{name: "granted, then finished", more: []event.Event{granted("a", 3, "agents"), done("a")}, wantGranted: true},
		{name: "dropped by relaunch", more: []event.Event{relaunched("a", 1)}},
		{name: "dropped by finish", more: []event.Event{failed("a")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, append(slices.Clone(base), tt.more...)...)
			waiting, granted := s.Queue.Outcome(3)
			if waiting != tt.wantWaiting || granted != tt.wantGranted {
				t.Errorf("Outcome = %v, %v; want %v, %v", waiting, granted, tt.wantWaiting, tt.wantGranted)
			}
		})
	}
}

func TestQueueWithdraw(t *testing.T) {
	s, _ := replay(t, applied(task("a")), started("a", 1), requested("a", "agents"))
	got := s.Queue.Withdraw(3)
	if !slices.Equal(decided(got), []string{"resource.withdrawn a"}) || got[0].Attempt != 1 {
		t.Errorf("Withdraw of a waiting request = %v", got)
	}
	if got := s.Queue.Withdraw(99); got != nil {
		t.Errorf("Withdraw of no request = %v, want nothing", decided(got))
	}
}

func TestQueueInGrantOrder(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b")), started("a", 1), started("b", 1),
		requested("b", "agents"), requested("a", "agents"), requested("b", "staging"))
	var got []int64
	for _, r := range s.Queue.InGrantOrder(&s.Tasks) {
		got = append(got, r.Seq)
	}
	if want := []int64{5, 4, 6}; !slices.Equal(got, want) {
		t.Errorf("grant order = %v, want %v", got, want)
	}
}
