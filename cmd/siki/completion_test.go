package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

func TestCompletion(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	appendEvents(t, dir, coretest.Started("a", 1), coretest.Failed("a"))

	tests := []struct {
		args []string
		want []string
	}{
		{args: []string{"task"}, want: []string{"show", "set", "milestone", "retry"}},
		{args: []string{"task", "show"}, want: []string{"a", "b"}},
		{args: []string{"task", "show", "a"}, want: nil},
		{args: []string{"task", "show", "--j"}, want: []string{"--json"}},
		{args: []string{"task", "retry"}, want: []string{"a"}},
		{args: []string{"task", "retry", "a"}, want: nil},
		{args: []string{"resource", "acquire"}, want: []string{"agents", "staging"}},
		{args: []string{"resource", "release", "agents"}, want: []string{"staging"}},
		{args: []string{"completion"}, want: []string{"bash", "zsh", "fish"}},
		{args: []string{"--project"}, want: []string{"e2e"}},
		{args: []string{"task", "show", "--project"}, want: []string{"e2e"}},
		{args: []string{"task", "show", "--project", "e2e"}, want: []string{"a", "b"}},
		{args: []string{"event", "list", "--type"}, want: eventTypes()},
		{args: []string{"task", "show", "--type"}, want: nil}, // only event list has --type
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			out := siki(t, dir, append(tt.args, "--generate-shell-completion")...)
			if got := suggestions(out); !slices.Equal(got, tt.want) {
				t.Errorf("suggestions = %q, want %q", got, tt.want)
			}
		})
	}
}

func eventTypes() []string {
	var types []string
	for _, t := range event.Types() {
		types = append(types, string(t))
	}
	return types
}

// suggestions returns the values of completion output, dropping each line's
// description after the first ":".
func suggestions(out string) []string {
	var values []string
	for line := range strings.Lines(out) {
		v, _, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
		values = append(values, v)
	}
	return values
}

// TestCompletionOutsideProject checks that a failed lookup suggests nothing
// instead of printing an error into the command line.
// TestCompletionRetryOmitsHistory checks that retry suggests only the failed
// tasks it accepts: a failed task removed from the plan is history (§4.6).
func TestCompletionRetryOmitsHistory(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	appendEvents(t, dir, coretest.Started("a", 1), coretest.Failed("a"), coretest.Started("b", 1), coretest.Failed("b"))
	writeFile(t, filepath.Join(dir, "rest.yaml"), "tasks:\n  - id: b\n", 0o644)
	siki(t, dir, "project", "apply", "--allow-remove", "rest.yaml")

	out := siki(t, dir, "task", "retry", "--generate-shell-completion")
	if got := suggestions(out); !slices.Equal(got, []string{"b"}) {
		t.Errorf("suggestions = %q, want [b]", got)
	}
}

// TestCompletionRunsNoAction checks that completing a command that writes
// only prints suggestions: it appends no events and writes no files.
func TestCompletionRunsNoAction(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	before := siki(t, dir, "event", "list", "--json")
	for _, args := range [][]string{
		{"project", "pause"},
		{"project", "apply", "plan.yaml"},
		{"task", "retry", "a"},
		{"task", "set", "k=v"},
		{"task", "milestone", "ready"},
		{"resource", "acquire", "agents"},
		{"task", "show", "--", "a"},
	} {
		siki(t, dir, append(args, "--generate-shell-completion")...)
	}
	if after := siki(t, dir, "event", "list", "--json"); after != before {
		t.Errorf("completion appended events:\n%s", strings.TrimPrefix(after, before))
	}

	empty := t.TempDir()
	siki(t, empty, "project", "init", "--generate-shell-completion")
	if _, err := os.Stat(filepath.Join(empty, "siki.yaml")); err == nil {
		t.Error("completing project init wrote siki.yaml")
	}
}

// TestCompletionTitles checks that a title stays on its value's line, as the
// description after the first ":".
func TestCompletionTitles(t *testing.T) {
	dir := newProject(t)
	writeFile(t, filepath.Join(dir, "titled.yaml"), "tasks:\n  - id: a\n    title: \"fix: the\\nlogin  page\"\n", 0o644)
	siki(t, dir, "project", "apply", "titled.yaml")
	out := siki(t, dir, "task", "show", "--generate-shell-completion")
	if want := "a:fix: the login page\n"; out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
}

func TestCompletionOutsideProject(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("SIKI_PROJECT", "")
	out, err := sikiErr(t.TempDir(), "task", "show", "--generate-shell-completion")
	if err != nil || out != "" {
		t.Errorf("out = %q, err = %v; want no output and no error", out, err)
	}
}

func TestCompletionScript(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, err := sikiErr(t.TempDir(), "completion", shell)
		if err != nil || !strings.Contains(out, "siki") {
			t.Errorf("completion %s: out = %.40q, err = %v", shell, out, err)
		}
		// fish would otherwise hide a project or task whose name starts with siki.
		if shell == "fish" && strings.Contains(out, `"siki*"`) {
			t.Errorf("completion fish still filters suggestions starting with siki:\n%s", out)
		}
	}
	for _, args := range [][]string{{"completion"}, {"completion", "pwsh"}, {"completion", "zsh", "extra"}} {
		if _, err := sikiErr(t.TempDir(), args...); !errors.Is(err, errUsage) {
			t.Errorf("siki %s: err = %v, want a usage error", strings.Join(args, " "), err)
		}
	}
	help := siki(t, t.TempDir(), "completion", "--help")
	if strings.Contains(strings.ToLower(help), "powershell") {
		t.Errorf("completion --help mentions PowerShell; siki is Unix only:\n%s", help)
	}
}

// appendEvents appends events to the project's log as run would.
func appendEvents(t *testing.T, dir string, events ...event.Event) {
	t.Helper()
	stateHome, _ := project.StateHome(os.Getenv)
	p, err := project.Resolve("", dir, stateHome)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Open(p.StateDir, time.Now).Update(context.Background(), func(*core.Board) ([]event.Event, error) {
		return events, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
