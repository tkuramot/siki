package main

import (
	"errors"
	"slices"
	"testing"
)

func TestCommandParse(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		maxArgs   int
		want      []string
		wantDef   string
		wantError bool
	}{
		{name: "flags after positionals", args: []string{".", "outputs.ref", "--default", "main"}, want: []string{".", "outputs.ref"}, wantDef: "main"},
		{name: "flags before positionals", args: []string{"--default", "main", ".", "x"}, want: []string{".", "x"}, wantDef: "main"},
		{name: "everything after -- is positional", args: []string{"--", "a", "--default", "b"}, want: []string{"a", "--default", "b"}},
		{name: "too many", args: []string{"a", "b", "c"}, maxArgs: 2, wantError: true},
		{name: "too few", args: nil, wantError: true},
		{name: "unknown flag", args: []string{"a", "--nope"}, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newCommand("test")
			def := c.fs.String("default", "", "")
			maxArgs := tt.maxArgs
			if maxArgs == 0 {
				maxArgs = -1
			}
			got, err := c.parse(tt.args, 1, maxArgs)
			if tt.wantError {
				if !errors.Is(err, errUsage) {
					t.Errorf("err = %v, want a usage error", err)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) || *def != tt.wantDef {
				t.Errorf("parse = %v, %v, --default %q; want %v, %q", got, err, *def, tt.want, tt.wantDef)
			}
		})
	}
}

func TestCommandIsSet(t *testing.T) {
	c := newCommand("test")
	c.fs.String("default", "", "")
	if _, err := c.parse([]string{"x", "--default", ""}, 1, 1); err != nil {
		t.Fatal(err)
	}
	if !c.isSet("default") || c.isSet("project") {
		t.Error("isSet does not reflect the command line")
	}
}

func TestWriterRequiresTask(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml")
	if _, err := sikiErr(dir, "task", "set", "ref=x"); err == nil {
		t.Error("task set without SIKI_TASK succeeded")
	}
}
