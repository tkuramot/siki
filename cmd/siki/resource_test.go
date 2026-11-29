package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

func openStore(t *testing.T, dir string) (*project.Project, *store.Store) {
	t.Helper()
	stateHome, _ := project.StateHome(os.Getenv)
	p, err := project.Resolve("", dir, stateHome)
	if err != nil {
		t.Fatal(err)
	}
	return p, store.Open(p.State, time.Now)
}

// settleOnce plays run's part for the first waiting request: it appends the
// events settle returns for it.
func settleOnce(t *testing.T, dir string, settle func(core.Request) event.Event) {
	_, st := openStore(t, dir)
	for range 500 {
		var done bool
		_, err := st.Update(context.Background(), func(s *core.State) ([]event.Event, error) {
			reqs := s.Queue.InGrantOrder(&s.Tasks)
			if len(reqs) == 0 {
				return nil, nil
			}
			done = true
			return []event.Event{settle(reqs[0])}, nil
		})
		if err != nil {
			t.Error(err)
			return
		}
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("no request appeared")
}

func grant(r core.Request) event.Event {
	return event.New(event.ResourceGranted, r.TaskID, event.ResourcesData{Resources: r.Resources, RequestSeq: r.Seq})
}

func relaunch(r core.Request) event.Event {
	return event.New(event.TaskRelaunched, r.TaskID, event.RelaunchedData{Attempt: r.Attempt})
}

func TestResourceAcquire(t *testing.T) {
	tests := []struct {
		name    string
		settle  func(core.Request) event.Event
		wantErr string
	}{
		{name: "granted", settle: grant},
		{name: "dropped by relaunch", settle: relaunch, wantErr: "dropped"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newProject(t)
			siki(t, dir, "project", "apply", "plan.yaml")
			startTask(t, dir, "a", "tok")
			go settleOnce(t, dir, tt.settle)
			_, err := sikiErr(dir, "resource", "acquire", "agents")
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("acquire = %v, want error %q", err, tt.wantErr)
			}
		})
	}
}

func TestResourceAcquireHeldAndOrder(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a", "tok")
	go settleOnce(t, dir, grant)
	siki(t, dir, "resource", "acquire", "staging")

	siki(t, dir, "resource", "acquire", "staging") // already held: returns at once
	if _, err := sikiErr(dir, "resource", "acquire", "agents"); err == nil || !strings.Contains(err.Error(), "declared after") {
		t.Errorf("acquire against declaration order = %v", err)
	}
	if out := siki(t, dir, "resource", "list"); !strings.Contains(out, "held by    a (attempt 1)") {
		t.Errorf("resource list:\n%s", out)
	}
	siki(t, dir, "resource", "release", "staging", "agents")
	if got := siki(t, dir, "task", "get", "a", "resources"); got != "[]\n" {
		t.Errorf("resources after release = %q", got)
	}
}

func TestResourceAcquireInterrupted(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a", "tok")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := newApp(dir, io.Discard, io.Discard).dispatch(ctx, []string{"resource", "acquire", "agents"})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("interrupted acquire = %v", err)
	}
	_, st := openStore(t, dir)
	s, err := st.Read()
	if err != nil {
		t.Fatal(err)
	}
	if reqs := s.Queue.InGrantOrder(&s.Tasks); len(reqs) != 0 {
		t.Errorf("requests still waiting after an interrupt: %v", reqs)
	}
}
