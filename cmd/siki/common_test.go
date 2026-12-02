package main

import (
	"encoding/json"
	"testing"
)

func TestFlagPositions(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml") // plan_seq 3, after the load's two events
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "flags after positionals", args: []string{"project", "apply", "plan.yaml", "--dry-run", "--base-seq", "3"}, want: "dry run against plan_seq 3\n"},
		{name: "flags before positionals", args: []string{"project", "apply", "--dry-run", "--base-seq", "3", "plan.yaml"}, want: "dry run against plan_seq 3\n"},
		{name: "flag value is parsed", args: []string{"project", "apply", "plan.yaml", "--dry-run", "--base-seq", "0"}, wantErr: true}, // plan_seq is 3

		{name: "everything after -- is positional", args: []string{"task", "show", "--", "a", "--json"}, wantErr: true}, // --json is a second task
		{name: "too many", args: []string{"task", "show", "a", "b"}, wantErr: true},
		{name: "too few", args: []string{"task", "show"}, wantErr: true},
		{name: "unknown flag", args: []string{"task", "show", "a", "--nope"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sikiErr(dir, tt.args...)
			if tt.wantErr {
				if err == nil {
					t.Errorf("siki %v succeeded", tt.args)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("siki %v = %q, %v; want %q", tt.args, got, err, tt.want)
			}
		})
	}
}

func TestPipelineTaskRequiresTask(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	if _, err := sikiErr(dir, "task", "set", "ref=x"); err == nil {
		t.Error("task set without SIKI_TASK succeeded")
	}
}

// --project names the project before the noun, from a directory without siki.yaml.
func TestProjectFlagBeforeNoun(t *testing.T) {
	newProject(t)
	var p projectJSON
	if err := json.Unmarshal([]byte(siki(t, t.TempDir(), "--project", "e2e", "project", "show", "--json")), &p); err != nil || p.Name != "e2e" {
		t.Errorf("project show --json = %+v, %v; want e2e", p, err)
	}
}
