package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProjectInitRefusesSameNameElsewhere(t *testing.T) {
	dir := newProject(t)
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "siki.yaml"), testConfig, 0o644)
	if _, err := sikiErr(other, "project", "init"); err == nil {
		t.Fatal("init of a second siki.yaml with the same name succeeded")
	}
	if _, err := sikiErr(dir, "project", "show"); err != nil {
		t.Errorf("first project broken: %v", err)
	}
}

func TestProjectApply(t *testing.T) {
	dir := newProject(t)
	if out := siki(t, dir, "project", "apply", "plan.yaml", "--dry-run"); !strings.Contains(out, "add") {
		t.Errorf("dry run = %q, want added tasks", out)
	}
	if got := showProject(t, dir).PlanSeq; got != 0 {
		t.Fatalf("plan_seq after a dry run = %d, want 0", got)
	}
	var applied applyJSON
	if err := json.Unmarshal([]byte(siki(t, dir, "project", "apply", "plan.yaml", "--base-seq", "0", "--json")), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.BaseSeq != 0 || applied.PlanSeq == nil || *applied.PlanSeq != 1 || len(applied.Changes) != 2 {
		t.Errorf("apply --json = %+v, want base_seq 0, plan_seq 1, two changes", applied)
	}

	writeFile(t, filepath.Join(dir, "reordered.yaml"), "tasks:\n  - id: b\n    deps: [{task_id: a, milestone: ready}]\n  - id: a\n", 0o644)
	var dry applyJSON
	if err := json.Unmarshal([]byte(siki(t, dir, "project", "apply", "reordered.yaml", "--dry-run", "--json")), &dry); err != nil {
		t.Fatal(err)
	}
	if dry.BaseSeq != 1 || dry.PlanSeq != nil || len(dry.Changes) != 2 || !slices.Equal(dry.Changes[0].Fields, []string{"order"}) {
		t.Errorf("apply --dry-run --json of a reorder = %+v, want base_seq 1, no plan_seq, both tasks moved", dry)
	}
	if out := siki(t, dir, "project", "apply", "plan.yaml"); out != "no changes; plan_seq 1\n" {
		t.Errorf("unchanged apply = %q", out)
	}
	if got := showProject(t, dir).PlanSeq; got != 1 {
		t.Errorf("plan_seq after an unchanged apply = %d, want 1", got)
	}
	if _, err := sikiErr(dir, "project", "apply", "plan.yaml", "--base-seq", "0"); err == nil {
		t.Error("apply with a stale --base-seq succeeded")
	}

	writeFile(t, filepath.Join(dir, "smaller.yaml"), "tasks: [{id: a}]\n", 0o644)
	if _, err := sikiErr(dir, "project", "apply", "smaller.yaml"); err == nil {
		t.Error("dropping a pending task without --allow-remove succeeded")
	}
	if out := siki(t, dir, "project", "apply", "smaller.yaml", "--allow-remove"); !strings.Contains(out, "remove     b\nplan_seq 1 -> 2\n") {
		t.Errorf("apply --allow-remove = %q, want a remove", out)
	}
}

func TestProjectApplyRejectsBadPlan(t *testing.T) {
	dir := newProject(t)
	writeFile(t, filepath.Join(dir, "bad.yaml"), "tasks: [{id: a, deps: [{task_id: a, milestone: nope}]}]\n", 0o644)
	if _, err := sikiErr(dir, "project", "apply", "bad.yaml"); err == nil {
		t.Error("apply of an invalid plan succeeded")
	}
}

func TestProjectPauseResume(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "pause")
	if !showProject(t, dir).Paused {
		t.Error("not paused after pause")
	}
	siki(t, dir, "project", "resume")
	if showProject(t, dir).Paused {
		t.Error("paused after resume")
	}
}

func TestProjectShow(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	out := siki(t, dir, "project", "show")
	for _, want := range []string{"a", "active", "b", "waits for a to reach ready"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
}

func TestProjectResolvesByName(t *testing.T) {
	newProject(t)
	t.Setenv("SIKI_PROJECT", "e2e")
	if _, err := sikiErr(t.TempDir(), "project", "show"); err != nil {
		t.Errorf("show via $SIKI_PROJECT from elsewhere: %v", err)
	}
}

func TestChangeText(t *testing.T) {
	tests := []struct {
		c    changeJSON
		want string
	}{
		{changeJSON{TaskID: "a", Kind: "add"}, "add        a"},
		{changeJSON{TaskID: "a", Kind: "modify", Fields: []string{"deps", "order"}}, "modify     a (deps, order)"},
	}
	for _, tt := range tests {
		if got := changeText(tt.c); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.c, got, tt.want)
		}
	}
}
