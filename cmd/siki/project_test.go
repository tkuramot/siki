package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	// seqs 1 and 2 are newProject's load.
	if applied.BaseSeq != 0 || applied.PlanSeq == nil || *applied.PlanSeq != 3 || len(applied.Changes) != 2 {
		t.Errorf("apply --json = %+v, want base_seq 0, plan_seq 3, two changes", applied)
	}

	writeFile(t, filepath.Join(dir, "reordered.yaml"), "tasks:\n  - id: b\n    deps: [{task_id: a, milestone: ready}]\n  - id: a\n", 0o644)
	var dry applyJSON
	if err := json.Unmarshal([]byte(siki(t, dir, "project", "apply", "reordered.yaml", "--dry-run", "--json")), &dry); err != nil {
		t.Fatal(err)
	}
	if dry.BaseSeq != 3 || dry.PlanSeq != nil || len(dry.Changes) != 2 || !slices.Equal(dry.Changes[0].Fields, []string{"order"}) {
		t.Errorf("apply --dry-run --json of a reorder = %+v, want base_seq 3, no plan_seq, both tasks moved", dry)
	}
	if out := siki(t, dir, "project", "apply", "plan.yaml"); out != "no changes; plan_seq 3\n" {
		t.Errorf("unchanged apply = %q", out)
	}
	if got := showProject(t, dir).PlanSeq; got != 3 {
		t.Errorf("plan_seq after an unchanged apply = %d, want 3", got)
	}
	if _, err := sikiErr(dir, "project", "apply", "plan.yaml", "--base-seq", "0"); err == nil {
		t.Error("apply with a stale --base-seq succeeded")
	}

	writeFile(t, filepath.Join(dir, "smaller.yaml"), "tasks: [{id: a}]\n", 0o644)
	if _, err := sikiErr(dir, "project", "apply", "smaller.yaml"); err == nil {
		t.Error("dropping a pending task without --allow-remove succeeded")
	}
	if out := siki(t, dir, "project", "apply", "smaller.yaml", "--allow-remove"); !strings.Contains(out, "remove     b\nplan_seq 3 -> 4\n") {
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

// siki project load makes the declarations of siki.yaml those in effect; until
// then, project show warns and the board keeps the ones loaded (§8, D22).
func TestProjectLoad(t *testing.T) {
	dir := newProject(t)
	if out := siki(t, dir, "project", "load"); out != "no changes\n" {
		t.Errorf("load of an unchanged siki.yaml = %q", out)
	}
	siki(t, dir, "project", "apply", "plan.yaml")

	edited := strings.Replace(testConfig, "milestones: [ready]", "milestones: [ready, merged]\nlimits: {speculation_depth: 2}", 1)
	writeFile(t, filepath.Join(dir, "siki.yaml"), edited, 0o644)
	var stderr bytes.Buffer
	if err := newApp(dir, io.Discard, &stderr).dispatch(context.Background(), []string{"project", "show"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "milestones, limits in siki.yaml not in effect; run siki project load") {
		t.Errorf("project show warning = %q", stderr.String())
	}
	if got := showProject(t, dir).Milestones; !slices.Equal(got, []string{"ready"}) {
		t.Errorf("milestones before load = %v, want [ready]", got)
	}
	if out := siki(t, dir, "project", "load"); out != "loaded milestones, limits\n" {
		t.Errorf("load = %q", out)
	}
	if p := showProject(t, dir); !slices.Equal(p.Milestones, []string{"ready", "merged"}) || p.Limits.SpeculationDepth != 2 {
		t.Errorf("after load: milestones %v, limits %+v", p.Milestones, p.Limits)
	}

	// The plan's dependency on ready keeps it from being dropped.
	writeFile(t, filepath.Join(dir, "siki.yaml"), strings.Replace(edited, "[ready, merged]", "[merged]", 1), 0o644)
	if _, err := sikiErr(dir, "project", "load"); err == nil || !strings.Contains(err.Error(), "task b depends on milestone ready of a") {
		t.Errorf("load dropping a milestone the plan names: err = %v", err)
	}
	if got := showProject(t, dir).Milestones; !slices.Equal(got, []string{"ready", "merged"}) {
		t.Errorf("milestones after a rejected load = %v", got)
	}
}

// run warns on start while siki.yaml differs from what is in effect (§8, D22).
func TestProjectRunWarnsUnloaded(t *testing.T) {
	dir := newProject(t)
	writeFile(t, filepath.Join(dir, "siki.yaml"), strings.Replace(testConfig, "capacity: 1}", "capacity: 2}", 1), 0o644)
	var stderr bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// The warning comes before run starts, so whether it then runs does not matter here.
	_ = newApp(dir, io.Discard, &stderr).dispatch(ctx, []string{"project", "run"})
	if !strings.Contains(stderr.String(), "resources in siki.yaml not in effect; run siki project load") {
		t.Errorf("run warning = %q", stderr.String())
	}
}

// A pipeline names its project by $SIKI_PROJECT, so a half-saved siki.yaml
// does not fail its reads and writes; the commands that read siki.yaml stop,
// except show, which warns (§8).
func TestMalformedConfig(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	startTask(t, dir, "a")
	go settleOnce(t, dir, grant)
	siki(t, dir, "resource", "acquire", "agents")
	writeFile(t, filepath.Join(dir, "siki.yaml"), "name: e2e\nresourc", 0o644)

	t.Setenv("SIKI_PROJECT", "e2e")
	siki(t, dir, "task", "set", "ref=abc")
	siki(t, dir, "task", "milestone", "ready")
	siki(t, dir, "resource", "acquire", "agents") // already held: returns at once
	siki(t, dir, "resource", "release", "agents")
	siki(t, dir, "task", "show", ".")
	siki(t, dir, "event", "list")
	var stderr bytes.Buffer
	if err := newApp(dir, io.Discard, &stderr).dispatch(context.Background(), []string{"project", "show"}); err != nil {
		t.Errorf("show: %v", err)
	}
	if !strings.Contains(stderr.String(), "warning: ") || !strings.Contains(stderr.String(), "siki.yaml") {
		t.Errorf("show warning = %q, want one naming siki.yaml", stderr.String())
	}
	for _, args := range [][]string{{"project", "load"}, {"project", "run"}} {
		if _, err := sikiErr(dir, args...); err == nil {
			t.Errorf("%s with a malformed siki.yaml succeeded", strings.Join(args, " "))
		}
	}

	t.Setenv("SIKI_PROJECT", "")
	if _, err := sikiErr(dir, "project", "show"); err == nil {
		t.Error("show found from the directory of a malformed siki.yaml succeeded")
	}
}
