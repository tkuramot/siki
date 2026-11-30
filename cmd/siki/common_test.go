package main

import "testing"

func TestFlagPositions(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "flags after positionals", args: []string{"project", "apply", "plan.yaml", "--dry-run", "--base", "1"}},
		{name: "flags before positionals", args: []string{"project", "apply", "--dry-run", "--base", "1", "plan.yaml"}},
		{name: "flag value is parsed", args: []string{"project", "apply", "plan.yaml", "--dry-run", "--base", "0"}, wantErr: true}, // plan_seq is 1
		{name: "--project before the noun", args: []string{"--project", "e2e", "task", "get", "a", "state"}, want: "pending\n"},
		{name: "everything after -- is positional", args: []string{"task", "get", "--", "a", "--project"}, wantErr: true}, // --project is a missing path
		{name: "too many", args: []string{"task", "get", "a", "b", "c"}, wantErr: true},
		{name: "too few", args: []string{"task", "get"}, wantErr: true},
		{name: "unknown flag", args: []string{"task", "get", "a", "--nope"}, wantErr: true},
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
