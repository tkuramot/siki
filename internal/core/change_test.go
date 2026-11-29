package core

import "testing"

func TestChangeString(t *testing.T) {
	tests := []struct {
		c    Change
		want string
	}{
		{Change{TaskID: "a", Kind: Added}, "add        a"},
		{Change{TaskID: "a", Kind: Modified, Fields: []string{"deps", "vars"}}, "modify     a (deps, vars)"},
	}
	for _, tt := range tests {
		if got := tt.c.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.c, got, tt.want)
		}
	}
}
