package runloop

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

// dummyPipeline behaves by task ID: "ok" exits 0, "bad" exits 3, "quick-*"
// sleeps briefly and exits 0, and any other task sleeps until killed.
const dummyPipeline = `#!/bin/sh
echo "project=$SIKI_PROJECT task=$SIKI_TASK token=$SIKI_ATTEMPT_TOKEN dir=$(pwd)"
case "$SIKI_TASK" in
  ok) exit 0 ;;
  bad) exit 3 ;;
  quick-*) sleep 0.05; exit 0 ;;
  *) exec sleep 60 ;;
esac
`

// newProject initializes a project whose plan has the given independent tasks.
func newProject(t *testing.T, taskIDs ...string) (*project.Project, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "siki.yaml"), "name: test\npipeline: [./pipeline]\nresources: {agents: 1}\n", 0o644)
	writeFile(t, filepath.Join(dir, "pipeline"), dummyPipeline, 0o755)
	p, err := project.Init(dir, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	st := store.Open(p.StateDir, time.Now)
	var tasks []plan.Task
	for _, id := range taskIDs {
		tasks = append(tasks, coretest.Task(id))
	}
	appendEvents(t, st, coretest.Applied(tasks...))
	return p, st
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

// appendEvents appends the events and returns them with seq assigned.
func appendEvents(t *testing.T, st *store.Store, events ...event.Event) []event.Event {
	t.Helper()
	added, err := st.Update(context.Background(), func(*core.State) ([]event.Event, error) { return events, nil })
	if err != nil {
		t.Fatal(err)
	}
	return added
}

// background runs the runloop and returns a function that stops it and
// waits for it to return.
func background(t *testing.T, p *project.Project, st *store.Store) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- Run(ctx, p, st, Options{PollInterval: 10 * time.Millisecond}) }()
	return func() {
		cancel()
		if err := <-errc; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
}

func read(t *testing.T, st *store.Store) *core.State {
	t.Helper()
	s, err := st.Read()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// awaitState polls the state until cond holds.
func awaitState(t *testing.T, st *store.Store, what string, cond func(*core.State) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond(read(t, st)) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func stateIs(id string, want core.TaskState) func(*core.State) bool {
	return func(s *core.State) bool { return s.Tasks.Get(id).State == want }
}

func pid(t *testing.T, p *project.Project, taskID string) (int, bool) {
	t.Helper()
	data, err := os.ReadFile(p.StateDir.PIDFile(taskID))
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return n, err == nil
}

func TestRunRecordsExits(t *testing.T) {
	p, st := newProject(t, "ok", "bad")
	stop := background(t, p, st)
	awaitState(t, st, "ok done", stateIs("ok", core.Done))
	awaitState(t, st, "bad failed", stateIs("bad", core.Failed))
	stop()

	if code := read(t, st).Tasks.Get("bad").ExitCode; code == nil || *code != 3 {
		t.Errorf("exit code = %v, want 3", code)
	}
}

// Stopping run leaves the task active; the next run relaunches it with the
// same attempt and token (§6.2).
func TestRunStopAndRelaunch(t *testing.T) {
	p, st := newProject(t, "slow")
	stop := background(t, p, st)
	awaitState(t, st, "slow active", stateIs("slow", core.Active))
	before := *read(t, st).Tasks.Get("slow")
	stop()

	if got := read(t, st).Tasks.Get("slow").State; got != core.Active {
		t.Fatalf("after stop: %s, want active", got)
	}
	stop = background(t, p, st)
	awaitState(t, st, "pipeline relaunched", func(*core.State) bool { _, ok := pid(t, p, "slow"); return ok })
	stop()
	after := read(t, st).Tasks.Get("slow")
	if after.Attempt != before.Attempt || after.Token != before.Token {
		t.Errorf("relaunch changed the attempt: %d %q, want %d %q", after.Attempt, after.Token, before.Attempt, before.Token)
	}
}

// Killing a pipeline by hand fails its task (§4.2).
func TestRunKilledPipelineFails(t *testing.T) {
	p, st := newProject(t, "slow")
	stop := background(t, p, st)
	defer stop()
	awaitState(t, st, "pid file", func(*core.State) bool { _, ok := pid(t, p, "slow"); return ok })
	n, _ := pid(t, p, "slow")
	if err := syscall.Kill(n, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	awaitState(t, st, "slow failed", stateIs("slow", core.Failed))
	if code := read(t, st).Tasks.Get("slow").ExitCode; code != nil {
		t.Errorf("killed pipeline has exit code %d", *code)
	}
}

func TestRunRefuses(t *testing.T) {
	t.Run("second run", func(t *testing.T) {
		p, st := newProject(t)
		stop := background(t, p, st)
		defer stop()
		awaitState(t, st, "run.lock", func(*core.State) bool { _, err := os.Stat(p.StateDir.RunLockFile()); return err == nil })
		if err := Run(context.Background(), p, st, Options{PollInterval: time.Second}); err == nil {
			t.Error("second Run succeeded")
		}
	})
	t.Run("missing pipeline", func(t *testing.T) {
		p, st := newProject(t)
		if err := os.Remove(filepath.Join(p.Dir(), "pipeline")); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), p, st, Options{PollInterval: time.Second}); err == nil {
			t.Error("Run without a pipeline succeeded")
		}
	})
}

// A task can be active with no pipeline: run crashed between appending
// task.started and spawning, or crashed while the pipeline ran and it then
// finished unwatched. The next run relaunches it in the same attempt, and the
// relaunched pipeline's exit is recorded (§6.2).
func TestRunRelaunchesActiveTaskWithoutPipeline(t *testing.T) {
	p, st := newProject(t, "quick-a")
	appendEvents(t, st, coretest.Started("quick-a", 1))
	stop := background(t, p, st)
	awaitState(t, st, "quick-a done", stateIs("quick-a", core.Done))
	stop()

	a := read(t, st).Tasks.Get("quick-a")
	if a.Attempt != 1 {
		t.Errorf("attempt = %d, want 1: a relaunch continues the attempt", a.Attempt)
	}
	out, err := os.ReadFile(p.StateDir.AttemptLogFile("quick-a", 1))
	if err != nil || !strings.Contains(string(out), "token="+coretest.Token("quick-a", 1)) {
		t.Errorf("relaunched pipeline did not get the attempt's token: %q, %v", out, err)
	}
}

// A request left waiting when run stopped belongs to the killed pipeline:
// the next run records the relaunch before any grant, so it is never granted (§4.4).
func TestRunDropsWaitingRequestsOnRestart(t *testing.T) {
	p, st := newProject(t, "slow")
	requestSeq := appendEvents(t, st, coretest.Started("slow", 1), coretest.Requested("slow", "agents"))[1].Seq
	stop := background(t, p, st)
	awaitState(t, st, "pipeline relaunched", func(*core.State) bool { _, ok := pid(t, p, "slow"); return ok })
	stop()

	s := read(t, st)
	if waiting, granted := s.Queue.Outcome(requestSeq); waiting || granted {
		t.Errorf("request after restart: waiting %v, granted %v; want dropped", waiting, granted)
	}
}
