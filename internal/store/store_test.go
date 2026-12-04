package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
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

// another returns a store on the same log, standing in for another process.
func another(s *Store) *Store { return &Store{log: s.log} }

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

// The board a store keeps matches a replay of the whole log, whatever was
// appended meanwhile and from where.
func TestUpdateReplaysAppendedEvents(t *testing.T) {
	s, seq := newStore(t)
	other := another(s)
	steps := []struct {
		name  string
		store *Store
		e     event.Event
	}{
		{"granted by another", other, coretest.Granted("a", seq, "agents")},
		{"outputs set here", s, coretest.OutputsSet("a", map[string]string{"ref": "x"})},
		{"released by another", other, coretest.Released("a", "agents")},
		{"reached by another", other, coretest.Reached("a", "ready")},
	}
	for _, step := range steps {
		if err := appendEvent(step.store, step.e); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		want, err := s.Read()
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Update(context.Background(), func(got *core.Board) ([]event.Event, error) {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: kept board\n%+v\nwant\n%+v", step.name, got, want)
			}
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A store notices that the log was replaced by a shorter one and replays it
// from the start.
func TestUpdateReplacedLog(t *testing.T) {
	dir := project.StateDir(t.TempDir())
	s := Open(dir, time.Now)
	for _, e := range []event.Event{coretest.Applied(coretest.Task("a"), coretest.Task("b")), coretest.Paused()} {
		if err := appendEvent(s, e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Update(context.Background(), func(*core.Board) ([]event.Event, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir.EventsFile()); err != nil {
		t.Fatal(err)
	}
	if err := appendEvent(another(s), coretest.Applied(coretest.Task("d"))); err != nil {
		t.Fatal(err)
	}
	_, err := s.Update(context.Background(), func(b *core.Board) ([]event.Event, error) {
		if b.Paused || b.Tasks.Get("a") != nil || b.Tasks.Get("d") == nil || b.LastSeq != 1 {
			t.Errorf("board kept the replaced log: paused %v, tasks %v, last seq %d", b.Paused, b.Tasks.All(), b.LastSeq)
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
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
			run := another(s)
			go func() {
				time.Sleep(20 * time.Millisecond)
				if err := appendEvent(run, tt.settle(seq)); err != nil {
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
