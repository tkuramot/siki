package main

import (
	"path/filepath"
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
	if _, err := sikiErr(dir, "project", "status"); err != nil {
		t.Errorf("first project broken: %v", err)
	}
}

func TestProjectApply(t *testing.T) {
	dir := newProject(t)
	if out := siki(t, dir, "project", "apply", "plan.yaml", "--dry-run"); !strings.Contains(out, "add") {
		t.Errorf("dry run = %q, want added tasks", out)
	}
	if got := siki(t, dir, "project", "get", "plan_seq"); got != "0\n" {
		t.Fatalf("plan_seq after a dry run = %q, want 0", got)
	}
	siki(t, dir, "project", "apply", "plan.yaml", "--base", "0")
	if _, err := sikiErr(dir, "project", "apply", "plan.yaml", "--base", "0"); err == nil {
		t.Error("apply with a stale --base succeeded")
	}

	writeFile(t, filepath.Join(dir, "smaller.yaml"), "tasks: [{id: a}]\n", 0o644)
	if _, err := sikiErr(dir, "project", "apply", "smaller.yaml"); err == nil {
		t.Error("dropping a pending task without --allow-remove succeeded")
	}
	if out := siki(t, dir, "project", "apply", "smaller.yaml", "--allow-remove"); !strings.Contains(out, "delete") {
		t.Errorf("apply --allow-remove = %q, want a delete", out)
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
	if got := siki(t, dir, "project", "get", "paused"); got != "true\n" {
		t.Errorf("paused after pause = %q", got)
	}
	siki(t, dir, "project", "resume")
	if got := siki(t, dir, "project", "get", "paused"); got != "false\n" {
		t.Errorf("paused after resume = %q", got)
	}
}

func TestProjectStatus(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a", "tok")
	out := siki(t, dir, "project", "status")
	for _, want := range []string{"a", "active", "b", "waits for a to reach ready"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestProjectResolvesByName(t *testing.T) {
	newProject(t)
	t.Setenv("SIKI_PROJECT", "e2e")
	if _, err := sikiErr(t.TempDir(), "project", "status"); err != nil {
		t.Errorf("status via $SIKI_PROJECT from elsewhere: %v", err)
	}
}
