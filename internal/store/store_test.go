package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
)

const poll = 5 * time.Millisecond

// newStore returns a store with task a active and a request for agents waiting at the returned seq.
func newStore(t *testing.T) (*Store, int64) {
	t.Helper()
	s := Open(project.StateDir(t.TempDir()), time.Now)
	evs, err := s.Update(context.Background(), func(*core.State) ([]event.Event, error) {
		req := event.New(event.ResourceRequested, "a", event.ResourcesData{Resources: []string{"agents"}})
		return []event.Event{
			event.New(event.PlanApplied, "", event.PlanData{Plan: plan.Plan{Tasks: []plan.Task{{ID: "a"}}}}),
			event.New(event.TaskStarted, "a", event.StartedData{Attempt: 1, Token: "tok"}),
			req,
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

func TestAwait(t *testing.T) {
	tests := []struct {
		name        string
		settle      func(seq int64) event.Event
		wantGranted bool
	}{
		{
			name: "granted",
			settle: func(seq int64) event.Event {
				return event.New(event.ResourceGranted, "a", event.ResourcesData{Resources: []string{"agents"}, RequestSeq: seq})
			},
			wantGranted: true,
		},
		{
			name:   "dropped by relaunch",
			settle: func(int64) event.Event { return event.New(event.TaskRelaunched, "a", event.RelaunchedData{Attempt: 1}) },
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
			granted, err := s.Await(context.Background(), seq, poll)
			if err != nil || granted != tt.wantGranted {
				t.Errorf("Await = %v, %v; want %v", granted, err, tt.wantGranted)
			}
		})
	}
}

func TestAwaitInterruptedWithdraws(t *testing.T) {
	s, seq := newStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Await(ctx, seq, poll); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Await = %v, want the context's error", err)
	}
	st, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := st.Queue.Outcome(seq); waiting {
		t.Error("request still waiting after an interrupted Await")
	}
}
