package core

import "testing"

func TestWaitString(t *testing.T) {
	tests := []struct {
		w    Wait
		want string
	}{
		{Wait{Kind: WaitPaused}, "project paused"},
		{Wait{Kind: WaitDone, TaskID: "a"}, "waits for a to be done"},
		{Wait{Kind: WaitMilestone, TaskID: "a", Milestone: "ready"}, "waits for a to reach ready"},
		{Wait{Kind: WaitDepth, TaskID: "a", Milestone: "ready", Depth: 2}, "waits for a to be done (speculation depth 2)"},
		{Wait{Kind: WaitResource, Resources: []string{"agents", "staging"}}, "waits for resource agents, staging"},
	}
	for _, tt := range tests {
		if got := tt.w.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.w, got, tt.want)
		}
	}
}
