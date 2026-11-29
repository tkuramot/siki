package core_test

import (
	"testing"

	"github.com/tkuramot/siki/internal/core"
)

func TestChangeString(t *testing.T) {
	tests := []struct {
		c    core.Change
		want string
	}{
		{core.Change{TaskID: "a", Kind: core.ChangeAdded}, "add        a"},
		{core.Change{TaskID: "a", Kind: core.ChangeModified, Fields: []string{"deps", "vars"}}, "modify     a (deps, vars)"},
	}
	for _, tt := range tests {
		if got := tt.c.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.c, got, tt.want)
		}
	}
}
