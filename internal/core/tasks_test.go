package core_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

func TestTasksDiff(t *testing.T) {
	history := []event.Event{
		coretest.Applied(coretest.Task("pending"), coretest.Task("active"), coretest.Task("failed"), coretest.Task("done")),
		coretest.Started("active", 1), coretest.Started("failed", 1), coretest.Failed("failed"), coretest.Started("done", 1), coretest.Done("done"),
	}
	unchanged := []plan.Task{coretest.Task("pending"), coretest.Task("active"), coretest.Task("failed"), coretest.Task("done")}
	tests := []struct {
		name    string
		plan    []plan.Task
		opts    core.ApplyOptions
		want    []string
		wantErr bool
	}{
		{name: "unchanged", plan: unchanged},
		{
			name: "reordered", plan: []plan.Task{coretest.Task("active"), coretest.Task("pending"), coretest.Task("failed"), coretest.Task("done")},
			want: []string{"modify active", "modify pending"},
		},
		{
			name: "an added task moves nothing", plan: []plan.Task{coretest.Task("new"), coretest.Task("pending"), coretest.Task("active"), coretest.Task("failed"), coretest.Task("done")},
			want: []string{"add new"},
		},
		{name: "added", plan: append(slices.Clone(unchanged), coretest.Task("new")), want: []string{"add new"}},
		{
			name: "active cannot be removed", plan: []plan.Task{coretest.Task("pending"), coretest.Task("failed"), coretest.Task("done")},
			opts: core.ApplyOptions{AllowRemove: true}, wantErr: true,
		},
		{name: "unfinished removal needs the flag", plan: []plan.Task{coretest.Task("active")}, wantErr: true},
		{
			name: "removal with the flag", plan: []plan.Task{coretest.Task("active")}, opts: core.ApplyOptions{AllowRemove: true},
			want: []string{"remove pending", "remove failed", "remove done"},
		},
		{
			name: "done may be dropped without a flag and still depended on",
			plan: []plan.Task{coretest.Task("pending", coretest.OnDone("done")), coretest.Task("active"), coretest.Task("failed")},
			want: []string{"modify pending", "remove done"},
		},
		{
			name: "dependency on a task becoming history that is not done",
			plan: []plan.Task{coretest.Task("pending", coretest.OnDone("failed")), coretest.Task("active")}, opts: core.ApplyOptions{AllowRemove: true},
			wantErr: true,
		},
		{name: "unknown dependency", plan: append(slices.Clone(unchanged), coretest.Task("new", coretest.OnDone("nope"))), wantErr: true},
		{name: "declared milestone", plan: append(slices.Clone(unchanged), coretest.Task("new", coretest.OnMilestone("active", "ready"))), want: []string{"add new"}},
		{name: "undeclared milestone", plan: append(slices.Clone(unchanged), coretest.Task("new", coretest.OnMilestone("active", "nope"))), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, slices.Clone(history)...)
			changes, err := b.Tasks.Diff(plan.Plan{Tasks: tt.plan}, coretest.Declarations(1), tt.opts)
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

func TestTasksDiffRestore(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b")), coretest.Started("a", 1), coretest.Done("a"), coretest.Applied(coretest.Task("b")))
	both := plan.Plan{Tasks: []plan.Task{coretest.Task("a"), coretest.Task("b")}}
	if _, err := b.Tasks.Diff(both, coretest.Declarations(1), core.ApplyOptions{}); err == nil {
		t.Error("restoring history without --allow-restore accepted")
	}
	if _, err := b.Tasks.Diff(both, coretest.Declarations(1), core.ApplyOptions{AllowRestore: true}); err != nil {
		t.Errorf("restore with --allow-restore: %v", err)
	}
}

func TestTasksDepWaits(t *testing.T) {
	chain := coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready")), coretest.Task("c", coretest.OnMilestone("b", "ready"), coretest.OnDone("a")))
	b, _ := coretest.Replay(t, chain, coretest.Started("a", 1), coretest.Reached("a", "ready"), coretest.Started("b", 1), coretest.Reached("b", "ready"))
	got := b.Tasks.DepWaits(coretest.Declarations(1), b.Tasks.Get("c"))
	want := []core.Wait{
		{Kind: core.WaitDepth, TaskID: "b", Milestone: "ready", Depth: 2},
		{Kind: core.WaitDepDone, TaskID: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DepWaits = %v, want %v", got, want)
	}
}

func TestTasksLookup(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")))
	if _, err := b.Tasks.Lookup("a"); err != nil {
		t.Error(err)
	}
	if _, err := b.Tasks.Lookup("b"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Lookup of an unknown task = %v, want ErrNotFound", err)
	}
}

func TestTasksHoldersAndWaiters(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Started("c", 1),
		coretest.Requested("a", "agents"), coretest.Granted("a", 5, "agents"), coretest.Requested("c", "agents"), coretest.Requested("b", "agents"))
	if got := b.Tasks.Holders("agents"); len(got) != 1 || got[0].TaskID != "a" || got[0].Attempt != 1 {
		t.Errorf("Holders = %+v", got)
	}
	var waiters []string
	for _, r := range b.Tasks.Waiters("agents") {
		waiters = append(waiters, r.TaskID)
	}
	if !slices.Equal(waiters, []string{"b", "c"}) {
		t.Errorf("Waiters = %v, want plan order", waiters)
	}
	if got := b.Tasks.Get("c").WaitingRequest; got == nil || got.Seq != 7 {
		t.Errorf("c.WaitingRequest = %+v", got)
	}
	if got := b.Tasks.Get("a").WaitingRequest; got != nil {
		t.Errorf("a.WaitingRequest = %+v, want none", got)
	}
}
