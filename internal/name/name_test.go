package name

import "testing"

func TestValid(t *testing.T) {
	tests := []struct {
		s         string
		name, key bool
	}{
		{s: "add-users-table", name: true, key: true},
		{s: "open_prs", name: false, key: true},
		{s: "Ready", name: false, key: false},
		{s: "", name: false, key: false},
		{s: "a.b", name: false, key: false},
		{s: "-x", name: false, key: false},
		{s: "x-", name: true, key: true},
		{s: "_x", name: false, key: true},
	}
	for _, tt := range tests {
		if got := Valid(tt.s); got != tt.name {
			t.Errorf("Valid(%q) = %v, want %v", tt.s, got, tt.name)
		}
		if got := ValidKey(tt.s); got != tt.key {
			t.Errorf("ValidKey(%q) = %v, want %v", tt.s, got, tt.key)
		}
	}
}
