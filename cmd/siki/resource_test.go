package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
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
	return p, store.Open(p.StateDir, time.Now)
}

// settleOnce plays run's part for the first waiting request: it appends the
// events settle returns for it.
func settleOnce(t *testing.T, dir string, settle func(core.Request) event.Event) {
	_, st := openStore(t, dir)
	for range 500 {
		var done bool
		_, err := st.Update(context.Background(), func(b *core.Board) ([]event.Event, error) {
			r := firstWaiting(b)
			if r == nil {
				return nil, nil
			}
			done = true
			return []event.Event{settle(*r)}, nil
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

// firstWaiting returns the waiting request of the first task that has one, or nil.
func firstWaiting(b *core.Board) *core.Request {
	for _, t := range b.Tasks.All() {
		if t.WaitingRequest != nil {
			return t.WaitingRequest
		}
	}
	return nil
}

func grant(r core.Request) event.Event { return coretest.Granted(r.TaskID, r.Seq, r.Resources...) }

func relaunch(r core.Request) event.Event { return coretest.Relaunched(r.TaskID, r.Attempt) }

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
			startTask(t, dir, "a")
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
	startTask(t, dir, "a")
	go settleOnce(t, dir, grant)
	siki(t, dir, "resource", "acquire", "staging")

	siki(t, dir, "resource", "acquire", "staging") // already held: returns at once
	if _, err := sikiErr(dir, "resource", "acquire", "agents"); err == nil || !strings.Contains(err.Error(), "declared after") {
		t.Errorf("acquire against declaration order = %v", err)
	}
	if out := siki(t, dir, "resource", "list"); !strings.Contains(out, "held by    a (attempt 1)") {
		t.Errorf("resource list:\n%s", out)
	}
	var lines []resourceJSON
	for _, line := range strings.Split(strings.TrimSuffix(siki(t, dir, "resource", "list", "--json"), "\n"), "\n") {
		var r resourceJSON
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("resource list --json line %q: %v", line, err)
		}
		lines = append(lines, r)
	}
	if len(lines) != 2 || lines[1].Name != "staging" || len(lines[1].Holders) != 1 || lines[1].Holders[0].TaskID != "a" {
		t.Errorf("resource list --json = %+v, want staging held by a", lines)
	}
	if out := siki(t, dir, "task", "show", "a"); !strings.Contains(out, "resources:\n  held staging since ") {
		t.Errorf("task show lacks the held resource:\n%s", out)
	}
	siki(t, dir, "resource", "release", "staging", "agents")
	if got := showTask(t, dir, "a").Resources; len(got) != 0 {
		t.Errorf("resources after release = %v", got)
	}
}

func TestResourceAcquireInterrupted(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := newApp(dir, io.Discard, io.Discard).dispatch(ctx, []string{"resource", "acquire", "agents"})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("interrupted acquire = %v", err)
	}
	_, st := openStore(t, dir)
	b, err := st.Read()
	if err != nil {
		t.Fatal(err)
	}
	if r := firstWaiting(b); r != nil {
		t.Errorf("request still waiting after an interrupt: %+v", *r)
	}
}

// A waiting request shows in the text views with when it was made.
func TestResourceWaitShown(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- newApp(dir, io.Discard, io.Discard).dispatch(ctx, []string{"resource", "acquire", "agents"})
	}()
	defer func() { cancel(); <-done }()
	for range 500 {
		if len(showTask(t, dir, "a").WaitingFor) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, args := range [][]string{{"task", "show", "a"}, {"project", "show"}} {
		if out := siki(t, dir, args...); !strings.Contains(out, "waits for resource agents since ") {
			t.Errorf("siki %v lacks the resource wait:\n%s", args, out)
		}
	}
}
