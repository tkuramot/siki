package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

// TestMain lets the test binary act as the siki CLI, so that the dummy
// pipeline below can call it as "$SIKI_BIN".
func TestMain(m *testing.M) {
	if os.Getenv("SIKI_TEST_AS_CLI") == "1" {
		cwd, _ := os.Getwd()
		a := &app{stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv, cwd: cwd, now: time.Now, poll: 20 * time.Millisecond}
		os.Exit(a.main(context.Background(), os.Args[1:]))
	}
	os.Exit(m.Run())
}

const testConfig = `name: e2e
pipeline: [./pipeline]
milestones: [ready]
resources:
  - {name: agents, capacity: 1}
  - {name: staging, capacity: 1}
`

const testPlan = `tasks:
  - id: a
  - id: b
    deps: [{task_id: a, milestone: ready}]
`

// newProject writes siki.yaml and plan.yaml into a new directory, initializes
// it, and returns the directory. The plan is not applied.
func newProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("SIKI_PROJECT", "")
	t.Setenv("SIKI_TASK", "")
	t.Setenv("SIKI_ATTEMPT_TOKEN", "")
	writeFile(t, filepath.Join(dir, "siki.yaml"), testConfig, 0o644)
	writeFile(t, filepath.Join(dir, "plan.yaml"), testPlan, 0o644)
	siki(t, dir, "project", "init")
	return dir
}

// startTask records a start of the task's next attempt as run would, and
// sets the environment run gives its pipeline. The token is coretest.Token.
func startTask(t *testing.T, dir, id string) {
	t.Helper()
	stateHome, _ := project.StateHome(os.Getenv)
	p, err := project.Resolve("", dir, stateHome)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	_, err = store.Open(p.StateDir, time.Now).Update(context.Background(), func(b *core.Board) ([]event.Event, error) {
		attempt := b.Tasks.Get(id).Attempt + 1
		token = coretest.Token(id, attempt)
		return []event.Event{coretest.Started(id, attempt)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SIKI_TASK", id)
	t.Setenv("SIKI_ATTEMPT_TOKEN", token)
}

func newApp(dir string, stdout, stderr io.Writer) *app {
	return &app{stdout: stdout, stderr: stderr, getenv: os.Getenv, cwd: dir, now: time.Now, poll: 10 * time.Millisecond}
}

// siki runs one command in-process and returns its stdout, failing the test on error.
func siki(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := sikiErr(dir, args...)
	if err != nil {
		t.Fatalf("siki %s: %v", strings.Join(args, " "), err)
	}
	return out
}

// sikiErr runs one command in-process and returns its stdout and error.
func sikiErr(dir string, args ...string) (string, error) {
	var out bytes.Buffer
	err := newApp(dir, &out, io.Discard).dispatch(context.Background(), args)
	return out.String(), err
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

func TestMainExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		ok   bool
	}{
		{args: []string{"--help"}, ok: true},
		{args: []string{"task", "get", "--help"}, ok: true},
		{args: nil},
		{args: []string{"task"}},
		{args: []string{"project", "explode"}},
		{args: []string{"project", "status", "--no-such-flag"}},
		{args: []string{"project", "status", "--project", "not-initialized"}},
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := newApp(t.TempDir(), &stdout, &stderr).main(context.Background(), tt.args)
			if (code == 0) != tt.ok {
				t.Errorf("exit code = %d, want success %v", code, tt.ok)
			}
			// A failure reports on stderr only, so a captured stdout stays clean (§7).
			if !tt.ok && (stdout.Len() > 0 || stderr.Len() == 0) {
				t.Errorf("stdout = %q, stderr = %q; want only stderr", stdout.String(), stderr.String())
			}
		})
	}
}

// dummyPipeline exercises the pipeline side of the contract (§6.1): a holds
// a resource, publishes an output, and reaches a milestone; b starts on that
// milestone and reads a's output.
const dummyPipeline = `#!/bin/sh
set -e
siki() { "$SIKI_BIN" "$@"; }
case "$SIKI_TASK" in
  a)
    siki resource acquire agents
    siki task set ref=branch-a
    siki task milestone ready
    siki resource release agents
    while [ "$(siki task get b state)" != done ]; do sleep 0.05; done
    ;;
  b)
    siki task set base="$(siki task get a outputs.ref)"
    ;;
esac
`

func TestEndToEnd(t *testing.T) {
	dir := newProject(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SIKI_TEST_AS_CLI", "1")
	t.Setenv("SIKI_BIN", bin)
	writeFile(t, filepath.Join(dir, "pipeline"), dummyPipeline, 0o755)
	siki(t, dir, "project", "apply", "plan.yaml")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- newApp(dir, io.Discard, io.Discard).dispatch(ctx, []string{"project", "run"}) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("project run: %v", err)
		}
	}()

	deadline := time.Now().Add(20 * time.Second)
	for siki(t, dir, "task", "get", "a", "state") != "done\n" {
		if time.Now().After(deadline) {
			t.Fatalf("a did not finish:\n%s", siki(t, dir, "project", "status"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := siki(t, dir, "task", "get", "b", "outputs.base"); got != "branch-a\n" {
		t.Errorf("b read a's output as %q, want branch-a", got)
	}
	var p struct {
		Resources []struct {
			Holders []string `json:"holders"`
		} `json:"resources"`
	}
	if err := json.Unmarshal([]byte(siki(t, dir, "project", "get")), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Resources[0].Holders) != 0 {
		t.Errorf("agents still held by %v", p.Resources[0].Holders)
	}
}
