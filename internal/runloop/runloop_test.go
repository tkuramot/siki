package runloop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/lock"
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
	writeFile(t, filepath.Join(dir, "siki.yaml"), "name: test\npipeline: [./pipeline]\nresources: [{name: agents, capacity: 1}]\n", 0o644)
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

// readConfig reads the project's siki.yaml, as siki project run does before Run.
func readConfig(t *testing.T, p *project.Project) *config.Config {
	t.Helper()
	cfg, err := p.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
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
	added, err := st.Update(context.Background(), func(*core.Board) ([]event.Event, error) { return events, nil })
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
	go func() { errc <- Run(ctx, p, readConfig(t, p), st, Options{PollInterval: 10 * time.Millisecond}) }()
	return func() {
		cancel()
		if err := <-errc; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
}

func read(t *testing.T, st *store.Store) *core.Board {
	t.Helper()
	b, err := st.Read()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// awaitBoard polls the board until cond holds.
func awaitBoard(t *testing.T, st *store.Store, what string, cond func(*core.Board) bool) {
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

func stateIs(id string, want core.TaskState) func(*core.Board) bool {
	return func(b *core.Board) bool { return b.Tasks.Get(id).State == want }
}

func TestRunRecordsExits(t *testing.T) {
	p, st := newProject(t, "ok", "bad")
	stop := background(t, p, st)
	awaitBoard(t, st, "ok done", stateIs("ok", core.Done))
	// run forgets a pipeline before it records the exit.
	if pid, ok := p.StateDir.ReadPID("ok"); ok {
		t.Errorf("PID %d still recorded after the pipeline exited", pid)
	}
	awaitBoard(t, st, "bad failed", stateIs("bad", core.Failed))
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
	awaitBoard(t, st, "slow active", stateIs("slow", core.Active))
	before := *read(t, st).Tasks.Get("slow")
	stop()

	if got := read(t, st).Tasks.Get("slow").State; got != core.Active {
		t.Fatalf("after stop: %s, want active", got)
	}
	stop = background(t, p, st)
	awaitBoard(t, st, "pipeline relaunched", func(*core.Board) bool { _, ok := p.StateDir.ReadPID("slow"); return ok })
	stop()
	after := read(t, st).Tasks.Get("slow")
	if after.Attempt != before.Attempt || after.TokenHash != before.TokenHash {
		t.Errorf("relaunch changed the attempt: %d %q, want %d %q", after.Attempt, after.TokenHash, before.Attempt, before.TokenHash)
	}
}

// Killing a pipeline by hand fails its task (§4.2).
func TestRunKilledPipelineFails(t *testing.T) {
	p, st := newProject(t, "slow")
	stop := background(t, p, st)
	defer stop()
	awaitBoard(t, st, "pid file", func(*core.Board) bool { _, ok := p.StateDir.ReadPID("slow"); return ok })
	n, _ := p.StateDir.ReadPID("slow")
	if err := syscall.Kill(n, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	awaitBoard(t, st, "slow failed", stateIs("slow", core.Failed))
	task := read(t, st).Tasks.Get("slow")
	if task.ExitCode != nil {
		t.Errorf("killed pipeline has exit code %d", *task.ExitCode)
	}
	if task.Error != "signal: killed" {
		t.Errorf("error = %q, want %q", task.Error, "signal: killed")
	}
}

// A pipeline that cannot be started fails its task with the reason (§6.2).
func TestRunFailsUnstartablePipeline(t *testing.T) {
	p, st := newProject(t, "ok")
	// A directory where the pipeline log belongs makes the spawn fail after the token is written.
	if err := os.MkdirAll(p.StateDir.PipelineLogFile("ok", 1), 0o755); err != nil {
		t.Fatal(err)
	}
	stop := background(t, p, st)
	awaitBoard(t, st, "ok failed", stateIs("ok", core.Failed))
	stop()
	if got := read(t, st).Tasks.Get("ok").Error; !strings.HasPrefix(got, "open pipeline log: ") {
		t.Errorf("error = %q, want it to start with %q", got, "open pipeline log: ")
	}
}

func TestRunRefuses(t *testing.T) {
	t.Run("second run", func(t *testing.T) {
		p, st := newProject(t)
		// Hold run.lock directly: waiting for a background Run to create the file
		// races with its flock, and the second Run could win the lock.
		held, err := lock.TryAcquire(p.StateDir.RunLockFile())
		if err != nil || held == nil {
			t.Fatalf("TryAcquire = %v, %v", held, err)
		}
		defer held.Release()
		// A Run that wrongly proceeds returns nil when ctx ends, instead of hanging the test.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := Run(ctx, p, readConfig(t, p), st, Options{PollInterval: time.Second}); err == nil {
			t.Error("second Run succeeded")
		}
	})
	t.Run("missing pipeline", func(t *testing.T) {
		p, st := newProject(t)
		if err := os.Remove(filepath.Join(p.Dir(), "pipeline")); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), p, readConfig(t, p), st, Options{PollInterval: time.Second}); err == nil {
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
	startAttempt(t, p, st, "quick-a")
	stop := background(t, p, st)
	awaitBoard(t, st, "quick-a done", stateIs("quick-a", core.Done))
	stop()

	a := read(t, st).Tasks.Get("quick-a")
	if a.Attempt != 1 {
		t.Errorf("attempt = %d, want 1: a relaunch continues the attempt", a.Attempt)
	}
	out, err := os.ReadFile(p.StateDir.PipelineLogFile("quick-a", 1))
	if err != nil || !strings.Contains(string(out), "token="+coretest.Token("quick-a", 1)) {
		t.Errorf("relaunched pipeline did not get the attempt's token: %q, %v", out, err)
	}
}

// A request left waiting when run stopped belongs to the killed pipeline:
// the next run records the relaunch before any grant, so it is never granted (§4.4).
func TestRunDropsWaitingRequestsOnRestart(t *testing.T) {
	p, st := newProject(t, "slow")
	startAttempt(t, p, st, "slow")
	requestSeq := appendEvents(t, st, coretest.Requested("slow", "agents"))[0].Seq
	stop := background(t, p, st)
	awaitBoard(t, st, "pipeline relaunched", func(*core.Board) bool { _, ok := p.StateDir.ReadPID("slow"); return ok })
	stop()

	b := read(t, st)
	if waiting, granted := b.Outcome(requestSeq); waiting || granted {
		t.Errorf("request after restart: waiting %v, granted %v; want dropped", waiting, granted)
	}
}

// startAttempt records attempt 1 of the task as run would before a crash: the
// token stored, then task.started appended.
func startAttempt(t *testing.T, p *project.Project, st *store.Store, id string) {
	t.Helper()
	if err := p.StateDir.WriteToken(id, 1, coretest.Token(id, 1)); err != nil {
		t.Fatal(err)
	}
	appendEvents(t, st, coretest.Started(id, 1))
}

// An active task whose token is lost or does not match the log cannot be
// continued: the relaunch fails it instead of spawning a pipeline (§6.2).
func TestRunFailsRelaunchWithoutToken(t *testing.T) {
	tests := []struct {
		name    string
		token   string // "" leaves no token file
		wantErr string
	}{
		{name: "missing", token: "", wantErr: "the attempt's token file is missing"},
		{name: "mismatched", token: "other-token", wantErr: "the attempt's token file does not match the log"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, st := newProject(t, "slow")
			if tt.token != "" {
				if err := p.StateDir.WriteToken("slow", 1, tt.token); err != nil {
					t.Fatal(err)
				}
			}
			appendEvents(t, st, coretest.Started("slow", 1))
			stop := background(t, p, st)
			awaitBoard(t, st, "slow failed", stateIs("slow", core.Failed))
			stop()
			if _, err := os.Stat(p.StateDir.PipelineLogFile("slow", 1)); err == nil {
				t.Error("a pipeline was spawned without the attempt's token")
			}
			if got := read(t, st).Tasks.Get("slow").Error; got != tt.wantErr {
				t.Errorf("error = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// A token file that exists but cannot be read may be a passing fault, so run
// stops instead of failing an attempt that a later run could continue (§6.2).
func TestRunStopsOnUnreadableToken(t *testing.T) {
	p, st := newProject(t, "slow")
	// A directory where the file should be makes reading it fail with EISDIR.
	if err := os.MkdirAll(p.StateDir.TokenFile("slow", 1), 0o755); err != nil {
		t.Fatal(err)
	}
	appendEvents(t, st, coretest.Started("slow", 1))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Run(ctx, p, readConfig(t, p), st, Options{PollInterval: 10 * time.Millisecond}); err == nil {
		t.Error("Run continued past an unreadable token")
	}
	if got := read(t, st).Tasks.Get("slow").State; got != core.Active {
		t.Errorf("state %s, want active", got)
	}
}
