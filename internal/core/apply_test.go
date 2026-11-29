package core

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

func TestApply(t *testing.T) {
	history := []event.Event{
		applied(task("pending"), task("active"), task("failed"), task("done")),
		started("active", 1), started("failed", 1), failed("failed"), started("done", 1), done("done"),
	}
	unchanged := []plan.Task{task("pending"), task("active"), task("failed"), task("done")}
	base, stale := int64(1), int64(0)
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
		{name: "matching base", plan: unchanged, opts: ApplyOptions{Base: &base}},
		{name: "stale base", plan: unchanged, opts: ApplyOptions{Base: &stale}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, slices.Clone(history)...)
			changes, events, err := s.Apply(plan.Plan{Tasks: tt.plan}, tt.opts)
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
			if len(events) != 1 || events[0].Type != event.PlanApplied {
				t.Errorf("events = %v, want one plan.applied", decided(events))
			}
		})
	}
}

func TestApplyRestore(t *testing.T) {
	s, _ := replay(t, applied(task("a"), task("b")), started("a", 1), done("a"), applied(task("b")))
	both := plan.Plan{Tasks: []plan.Task{task("a"), task("b")}}
	if _, _, err := s.Apply(both, ApplyOptions{}); err == nil {
		t.Error("restoring history without --allow-restore accepted")
	}
	if _, _, err := s.Apply(both, ApplyOptions{AllowRestore: true}); err != nil {
		t.Errorf("restore with --allow-restore: %v", err)
	}
}
