package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
)

const poll = 5 * time.Millisecond

// newStore returns a store with task a active and a request for agents waiting at the returned seq.
func newStore(t *testing.T) (*Store, int64) {
	t.Helper()
	s := Open(project.StateDir(t.TempDir()), time.Now)
	evs, err := s.Update(context.Background(), func(*core.Board) ([]event.Event, error) {
		return []event.Event{
			coretest.Applied(coretest.Task("a")),
			coretest.Started("a", 1),
			coretest.Requested("a", "agents"),
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, evs[2].Seq
}

func appendEvent(s *Store, e event.Event) error {
	_, err := s.Update(context.Background(), func(*core.Board) ([]event.Event, error) { return []event.Event{e}, nil })
	return err
}

func TestUpdateValidatesAgainstState(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Update(context.Background(), func(b *core.Board) ([]event.Event, error) {
		return b.Tasks.Get("a").SetOutputs("wrong", map[string]string{"ref": "x"})
	})
	if err == nil {
		t.Fatal("write with a wrong token accepted")
	}
	b, err := s.Read()
	if err != nil || len(b.Tasks.Get("a").Outputs) != 0 {
		t.Errorf("rejected write changed the state: %v, %v", b.Tasks.Get("a").Outputs, err)
	}
}

func TestAwaitGrant(t *testing.T) {
	tests := []struct {
		name        string
		settle      func(seq int64) event.Event
		wantGranted bool
	}{
		{
			name: "granted",
			settle: func(seq int64) event.Event {
				return coretest.Granted("a", seq, "agents")
			},
			wantGranted: true,
		},
		{
			name:   "dropped by relaunch",
			settle: func(int64) event.Event { return coretest.Relaunched("a", 1) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, seq := newStore(t)
			go func() {
				time.Sleep(20 * time.Millisecond)
				if err := appendEvent(s, tt.settle(seq)); err != nil {
					t.Error(err)
				}
			}()
			granted, err := s.AwaitGrant(context.Background(), seq, poll)
			if err != nil || granted != tt.wantGranted {
				t.Errorf("AwaitGrant = %v, %v; want %v", granted, err, tt.wantGranted)
			}
		})
	}
}

func TestAwaitGrantInterruptedWithdraws(t *testing.T) {
	s, seq := newStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.AwaitGrant(ctx, seq, poll); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AwaitGrant = %v, want the context's error", err)
	}
	b, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := b.Outcome(seq); waiting {
		t.Error("request still waiting after an interrupted AwaitGrant")
	}
}

// benchLog returns a store whose log holds about n events of ten tasks
// acquiring, releasing, and setting outputs, and the seq of its last request,
// which is granted.
func benchLog(b *testing.B, n int) (*Store, int64) {
	b.Helper()
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	var tasks []plan.Task
	for _, id := range ids {
		tasks = append(tasks, coretest.Task(id))
	}
	events := []event.Event{coretest.Applied(tasks...)}
	for _, id := range ids {
		events = append(events, coretest.Started(id, 1))
	}
	var request int64
	for i := 0; len(events) < n; i++ {
		id := ids[i%len(ids)]
		request = int64(len(events) + 1)
		events = append(events,
			coretest.Requested(id, "agents"),
			coretest.Granted(id, request, "agents"),
			coretest.Released(id, "agents"),
			coretest.OutputsSet(id, map[string]string{"ref": strconv.Itoa(i)}),
		)
	}
	s := Open(project.StateDir(b.TempDir()), time.Now)
	_, err := s.Update(context.Background(), func(*core.Board) ([]event.Event, error) { return events, nil })
	if err != nil {
		b.Fatal(err)
	}
	return s, request
}

var benchSizes = []int{1_000, 10_000, 100_000}

// BenchmarkUpdate measures one tick of run that decides nothing.
func BenchmarkUpdate(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("events=%d", n), func(b *testing.B) {
			s, _ := benchLog(b, n)
			for b.Loop() {
				if _, err := s.Update(context.Background(), func(*core.Board) ([]event.Event, error) { return nil, nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkAwaitGrant measures one poll of a waiting siki resource acquire.
func BenchmarkAwaitGrant(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("events=%d", n), func(b *testing.B) {
			s, request := benchLog(b, n)
			for b.Loop() {
				if granted, err := s.AwaitGrant(context.Background(), request, poll); err != nil || !granted {
					b.Fatalf("AwaitGrant = %v, %v", granted, err)
				}
			}
		})
	}
}
