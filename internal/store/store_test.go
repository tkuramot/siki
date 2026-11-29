package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
)

const poll = 5 * time.Millisecond

// newStore returns a store with task a active and a request for agents waiting at the returned seq.
func newStore(t *testing.T) (*Store, int64) {
	t.Helper()
	s := Open(project.StateDir(t.TempDir()), time.Now)
	evs, err := s.Update(context.Background(), func(*core.State) ([]event.Event, error) {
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
	_, err := s.Update(context.Background(), func(*core.State) ([]event.Event, error) { return []event.Event{e}, nil })
	return err
}

func TestUpdateValidatesAgainstState(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Update(context.Background(), func(st *core.State) ([]event.Event, error) {
		return st.Tasks.Get("a").SetOutputs("wrong", map[string]string{"ref": "x"})
	})
	if err == nil {
		t.Fatal("write with a wrong token accepted")
	}
	st, err := s.Read()
	if err != nil || len(st.Tasks.Get("a").Outputs) != 0 {
		t.Errorf("rejected write changed the state: %v, %v", st.Tasks.Get("a").Outputs, err)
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
	st, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := st.Queue.Outcome(seq); waiting {
		t.Error("request still waiting after an interrupted AwaitGrant")
	}
}
