package core

import (
	"reflect"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

func TestTasksChanges(t *testing.T) {
	history := []event.Event{
		applied(task("pending"), task("active"), task("failed"), task("done")),
		started("active", 1), started("failed", 1), failed("failed"), started("done", 1), done("done"),
	}
	unchanged := []plan.Task{task("pending"), task("active"), task("failed"), task("done")}
	tests := []struct {
		name    string
		plan    []plan.Task
		opts    ApplyOptions
		want    []string
		wantErr bool
	}{
		{name: "unchanged", plan: unchanged},
		{name: "added", plan: append(slices.Clone(unchanged), task("new")), want: []string{"add new"}},
		{
			name: "active cannot be removed", plan: []plan.Task{task("pending"), task("failed"), task("done")},
			opts: ApplyOptions{AllowRemove: true}, wantErr: true,
		},
		{name: "unfinished removal needs the flag", plan: []plan.Task{task("active")}, wantErr: true},
		{
			name: "removal with the flag", plan: []plan.Task{task("active")}, opts: ApplyOptions{AllowRemove: true},
			want: []string{"delete pending", "to-history failed", "to-history done"},
		},
		{
			name: "done may be dropped without a flag and still depended on",
			plan: []plan.Task{task("pending", onDone("done")), task("active"), task("failed")},
			want: []string{"modify pending", "to-history done"},
		},
		{
			name: "dependency on a task becoming history that is not done",
			plan: []plan.Task{task("pending", onDone("failed")), task("active")}, opts: ApplyOptions{AllowRemove: true},
			wantErr: true,
		},
		{name: "unknown dependency", plan: append(slices.Clone(unchanged), task("new", onDone("nope"))), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, slices.Clone(history)...)
			changes, err := s.Tasks.Changes(plan.Plan{Tasks: tt.plan}, tt.opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			var got []string
			for _, c := range changes {
				got = append(got, string(c.Kind)+" "+c.TaskID)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("changes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTasksChangesRestore(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b")), started("a", 1), done("a"), applied(task("b")))
	both := plan.Plan{Tasks: []plan.Task{task("a"), task("b")}}
	if _, err := s.Tasks.Changes(both, ApplyOptions{}); err == nil {
		t.Error("restoring history without --allow-restore accepted")
	}
	if _, err := s.Tasks.Changes(both, ApplyOptions{AllowRestore: true}); err != nil {
		t.Errorf("restore with --allow-restore: %v", err)
	}
}

func TestTasksBlockers(t *testing.T) {
	chain := applied(task("a"), task("b", onMilestone("a", "ready")), task("c", onMilestone("b", "ready"), onDone("a")))
	s, _ := replay(t, chain, started("a", 1), reached("a", "ready"), started("b", 1), reached("b", "ready"))
	got := s.Tasks.Blockers(cfg(1), s.Tasks.Get("c"))
	want := []Wait{
		{Kind: WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: WaitDone, TaskID: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Blockers = %v, want %v", got, want)
	}
}
