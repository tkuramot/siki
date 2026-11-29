package main

import (
	"strings"
	"testing"

	"github.com/tkuramot/siki/internal/core/coretest"
)

func TestTaskGet(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "dot is SIKI_TASK", args: []string{".", "id"}, want: "a\n"},
		{name: "path", args: []string{"b", "deps.0.milestone"}, want: "ready\n"},
		{name: "default for a missing path", args: []string{"a", "outputs.ref", "--default", "main"}, want: "main\n"},
		{name: "missing path", args: []string{"a", "outputs.ref"}, wantErr: true},
		{name: "unknown task even with a default", args: []string{"nope", "state", "--default", "x"}, wantErr: true},
		{name: "task argument is required", args: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sikiErr(dir, append([]string{"task", "get"}, tt.args...)...)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("task get = %q, %v; want %q, wantErr %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
	if out := siki(t, dir, "task", "get", "a"); strings.Contains(out, coretest.Token("a", 1)) {
		t.Errorf("task get prints the attempt token: %s", out)
	}
}

// Guarantee 5 end to end: a write needs the current attempt's token, and a
// rejection names the task and its attempt.
func TestTaskSet(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	siki(t, dir, "task", "set", "ref=abc", "empty=")
	if got := siki(t, dir, "task", "get", "a", "outputs.empty"); got != "\n" {
		t.Errorf("empty output = %q", got)
	}

	t.Setenv("SIKI_ATTEMPT_TOKEN", "stale")
	_, err := sikiErr(dir, "task", "set", "ref=x")
	if err == nil || !strings.Contains(err.Error(), "attempt 1") {
		t.Errorf("task set with a stale token = %v, want a rejection naming attempt 1", err)
	}
	if _, err := sikiErr(dir, "task", "set", "noequals"); err == nil {
		t.Error("task set without = succeeded")
	}
}

func TestTaskMilestone(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	siki(t, dir, "task", "milestone", "ready")
	siki(t, dir, "task", "milestone", "ready") // again: no-op
	if got := siki(t, dir, "task", "get", "a", "milestones"); got != `["ready"]`+"\n" {
		t.Errorf("milestones = %q", got)
	}
	if _, err := sikiErr(dir, "task", "milestone", "merged"); err == nil {
		t.Error("undeclared milestone accepted")
	}
}

func TestTaskRetryAndStatus(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	if _, err := sikiErr(dir, "task", "retry", "a"); err == nil {
		t.Error("retry of a pending task succeeded")
	}
	out := siki(t, dir, "task", "status", "b")
	if !strings.Contains(out, "a (ready): waits for a to reach ready") {
		t.Errorf("task status lacks the dependency wait:\n%s", out)
	}
}
