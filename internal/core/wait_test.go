package core_test

import (
	"testing"

	"github.com/tkuramot/siki/internal/core"
)

func TestWaitString(t *testing.T) {
	tests := []struct {
		w    core.Wait
		want string
	}{
		{core.Wait{Kind: core.WaitPaused}, "project paused"},
		{core.Wait{Kind: core.WaitDepDone, TaskID: "a"}, "waits for a to be done"},
		{core.Wait{Kind: core.WaitMilestone, TaskID: "a", Milestone: "ready"}, "waits for a to reach ready"},
		{core.Wait{Kind: core.WaitDepth, TaskID: "a", Milestone: "ready", Depth: 2}, "waits for a to be done (speculation depth 2)"},
		{core.Wait{Kind: core.WaitResource, Resources: []string{"agents", "staging"}}, "waits for resource agents, staging"},
	}
	for _, tt := range tests {
		if got := tt.w.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.w, got, tt.want)
		}
	}
}
