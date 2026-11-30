package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tkuramot/siki/internal/core/coretest"
)

// showTask returns the task JSON that siki task show --json prints.
func showTask(t *testing.T, dir, id string) taskJSON {
	t.Helper()
	var v taskJSON
	if err := json.Unmarshal([]byte(siki(t, dir, "task", "show", id, "--json")), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// showProject returns the project JSON that siki project show --json prints.
func showProject(t *testing.T, dir string) projectJSON {
	t.Helper()
	var v projectJSON
	if err := json.Unmarshal([]byte(siki(t, dir, "project", "show", "--json")), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTaskShow(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	tests := []struct {
		name    string
		args    []string
		wantID  string
		wantErr bool
	}{
		{name: "dot is SIKI_TASK", args: []string{"."}, wantID: "a"},
		{name: "by ID", args: []string{"b"}, wantID: "b"},
		{name: "unknown task", args: []string{"nope"}, wantErr: true},
		{name: "task argument is required", args: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := sikiErr(dir, append([]string{"task", "show", "--json"}, tt.args...)...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("task show = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			var v taskJSON
			if err := json.Unmarshal([]byte(out), &v); err != nil || v.ID != tt.wantID {
				t.Errorf("task show = %q, %v; want task %s", out, err, tt.wantID)
			}
		})
	}
	if out := siki(t, dir, "task", "show", "a", "--json"); strings.Contains(out, coretest.Token("a", 1)) {
		t.Errorf("task show prints the attempt token: %s", out)
	}
	b := showTask(t, dir, "b")
	if len(b.WaitingFor) != 1 || b.WaitingFor[0].Kind != "dependency" || b.WaitingFor[0].TaskID != "a" {
		t.Errorf("b waiting_for = %+v, want a's milestone", b.WaitingFor)
	}
	if a := showTask(t, dir, "a"); a.PipelineLog == "" {
		t.Error("an attempt's task JSON has no log path")
	}
}

// Guarantee 5 end to end: a write needs the current attempt's token, and a
// rejection names the task and its attempt.
func TestTaskSet(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	siki(t, dir, "task", "set", "ref=abc", "empty=")
	if got := showTask(t, dir, "a").Outputs; !reflect.DeepEqual(got, map[string]string{"ref": "abc", "empty": ""}) {
		t.Errorf("outputs = %v", got)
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
	if got := showTask(t, dir, "a").Milestones; !slices.Equal(got, []string{"ready"}) {
		t.Errorf("milestones = %v", got)
	}
	if _, err := sikiErr(dir, "task", "milestone", "merged"); err == nil {
		t.Error("undeclared milestone accepted")
	}
}

func TestTaskRetryAndShow(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	if _, err := sikiErr(dir, "task", "retry", "a"); err == nil {
		t.Error("retry of a pending task succeeded")
	}
	out := siki(t, dir, "task", "show", "b")
	if !strings.Contains(out, "a (ready): waits for a to reach ready\n") {
		t.Errorf("task show lacks the dependency wait:\n%s", out)
	}
}

func TestWaitText(t *testing.T) {
	since := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	tests := []struct {
		w    waitJSON
		want string
	}{
		{waitJSON{Kind: "pause"}, "project paused"},
		{waitJSON{Kind: "dependency", TaskID: "a"}, "waits for a to be done"},
		{waitJSON{Kind: "dependency", TaskID: "a", Milestone: "ready"}, "waits for a to reach ready"},
		{waitJSON{Kind: "speculation_depth", TaskID: "a", Milestone: "ready", Depth: 2}, "waits for a to be done (speculation depth 2)"},
		{waitJSON{Kind: "resource", Resources: []string{"agents", "staging"}, Since: &since}, "waits for resource agents, staging since 2026-12-01 09:30:00"},
	}
	for _, tt := range tests {
		if got := waitText(tt.w); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.w, got, tt.want)
		}
	}
}
