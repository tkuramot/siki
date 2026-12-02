package core_test

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
)

// Guarantee 5: writes come only from the current attempt while it is active.
func TestTaskAuthorize(t *testing.T) {
	tests := []struct {
		name    string
		events  []event.Event
		token   string
		wantErr bool
	}{
		{name: "current attempt", events: []event.Event{coretest.Started("a", 1)}, token: coretest.Token("a", 1)},
		{name: "current attempt after relaunch", events: []event.Event{coretest.Started("a", 1), coretest.Relaunched("a", 1)}, token: coretest.Token("a", 1)},
		{name: "no token", events: []event.Event{coretest.Started("a", 1)}, wantErr: true},
		{name: "not started", token: coretest.Token("a", 1), wantErr: true},
		{name: "failed attempt before retry", events: []event.Event{coretest.Started("a", 1), coretest.Failed("a")}, token: coretest.Token("a", 1), wantErr: true},
		{name: "earlier attempt after retry", events: []event.Event{coretest.Started("a", 1), coretest.Failed("a"), coretest.Retried("a"), coretest.Started("a", 2)}, token: coretest.Token("a", 1), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _ := coretest.Replay(t, append([]event.Event{coretest.Applied(coretest.Task("a"))}, tt.events...)...)
			if _, err := b.Tasks.Get("a").SetOutputs(tt.token, map[string]string{"ref": "x"}); (err != nil) != tt.wantErr {
				t.Errorf("SetOutputs err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestTaskSetOutputsRejectsMalformedKey(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a")), coretest.Started("a", 1))
	if _, err := b.Tasks.Get("a").SetOutputs(coretest.Token("a", 1), map[string]string{"Ref": "x"}); err == nil {
		t.Error("malformed output key accepted")
	}
}

func TestTaskReachMilestone(t *testing.T) {
	reached := []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Reached("a", "ready")}
	dropped := &config.Declarations{Milestones: []string{"merged"}}
	tests := []struct {
		name      string
		decl      *config.Declarations // coretest.Declarations if nil
		milestone string
		wantN     int
		wantErr   bool
	}{
		{name: "undeclared", milestone: "unknown", wantErr: true},
		{name: "already reached", milestone: "ready"},
		{name: "already reached, dropped by a load", decl: dropped, milestone: "ready"},
		{name: "new", milestone: "merged", wantN: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decl := tt.decl
			if decl == nil {
				decl = coretest.Declarations(1)
			}
			b, _ := coretest.Replay(t, append(slices.Clone(reached), coretest.Loaded(decl)...)...)
			got, err := b.ReachMilestone(b.Tasks.Get("a"), coretest.Token("a", 1), tt.milestone)
			if (err != nil) != tt.wantErr || len(got) != tt.wantN {
				t.Fatalf("ReachMilestone = %v, %v; want %d events, wantErr %v", coretest.TypesAndTaskIDs(got), err, tt.wantN, tt.wantErr)
			}
			if len(got) == 1 && got[0].Attempt != 1 {
				t.Errorf("event attempt = %d, want 1", got[0].Attempt)
			}
		})
	}
}

// Guarantee 3: acquisition in declaration order prevents deadlock (§4.4).
func TestTaskAcquire(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "open-prs", Capacity: 2}, config.Resource{Name: "staging", Capacity: 1})
	tests := []struct {
		name    string
		holding []string
		waiting []string
		request []string
		want    []string // resources requested; nil for no event
		wantErr bool
	}{
		{name: "first acquire", request: []string{"staging", "open-prs"}, want: []string{"staging", "open-prs"}},
		{name: "later declared while holding", holding: []string{"open-prs"}, request: []string{"staging"}, want: []string{"staging"}},
		{name: "earlier declared while holding", holding: []string{"staging"}, request: []string{"open-prs"}, wantErr: true},
		{name: "held resource is exempt", holding: []string{"staging"}, request: []string{"staging"}},
		{name: "held resource dropped by a load", holding: []string{"db"}, request: []string{"db"}},
		{name: "held resource dropped by a load comes first", holding: []string{"db"}, request: []string{"open-prs"}, want: []string{"open-prs"}},
		{name: "undeclared", request: []string{"db"}, wantErr: true},
		{name: "none", wantErr: true},
		{name: "while another request waits", holding: []string{"open-prs"}, waiting: []string{"staging"}, request: []string{"staging"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := []event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 1)}
			if tt.holding != nil {
				events = append(events, coretest.Requested("a", tt.holding...), coretest.Granted("a", 3, tt.holding...))
			}
			if tt.waiting != nil {
				events = append(events, coretest.Requested("a", tt.waiting...))
			}
			// Loaded last, so the seqs above stay as written.
			b, _ := coretest.Replay(t, append(events, coretest.Loaded(c)...)...)
			got, err := b.Acquire(b.Tasks.Get("a"), coretest.Token("a", 1), tt.request)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			var res []string
			if len(got) == 1 {
				var d event.ResourceRequestedData
				if err := got[0].Decode(&d); err != nil {
					t.Fatal(err)
				}
				res = d.Resources
			}
			if !slices.Equal(res, tt.want) {
				t.Errorf("requested %v, want %v", res, tt.want)
			}
		})
	}
}

func TestTaskRelease(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 1})
	// db was declared when it was granted, and a load dropped it since.
	b, _ := coretest.Replay(t, append([]event.Event{coretest.Applied(coretest.Task("a")), coretest.Started("a", 1), coretest.Requested("a", "agents", "db"), coretest.Granted("a", 3, "agents", "db")}, coretest.Loaded(c)...)...)
	tests := []struct {
		name      string
		resources []string
		wantN     int
		wantErr   bool
	}{
		{name: "not held", resources: []string{"staging"}},
		{name: "held", resources: []string{"agents"}, wantN: 1},
		{name: "held, dropped by a load", resources: []string{"db"}, wantN: 1},
		{name: "undeclared", resources: []string{"cache"}, wantErr: true},
		{name: "none", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := b.Release(b.Tasks.Get("a"), coretest.Token("a", 1), tt.resources)
			if (err != nil) != tt.wantErr || len(got) != tt.wantN {
				t.Errorf("Release = %v, %v; want %d events, wantErr %v", coretest.TypesAndTaskIDs(got), err, tt.wantN, tt.wantErr)
			}
		})
	}
}

func TestTaskRetry(t *testing.T) {
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("failed"), coretest.Task("active"), coretest.Task("pending"), coretest.Task("dropped")),
		coretest.Started("failed", 1), coretest.Failed("failed"), coretest.Started("active", 1), coretest.Started("dropped", 1), coretest.Failed("dropped"),
		coretest.Applied(coretest.Task("failed"), coretest.Task("active"), coretest.Task("pending")))
	tests := []struct {
		id      string
		wantErr bool
	}{
		{id: "failed"},
		{id: "active", wantErr: true},
		{id: "pending", wantErr: true},
		{id: "dropped", wantErr: true}, // history
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			if _, err := b.Tasks.Get(tt.id).Retry(); (err != nil) != tt.wantErr {
				t.Errorf("Retry err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Guarantee 6: a done task never changes state.
func TestTaskDecideExit(t *testing.T) {
	zero, one := 0, 1
	b, _ := coretest.Replay(t, coretest.Applied(coretest.Task("a"), coretest.Task("b"), coretest.Task("c")), coretest.Started("a", 1), coretest.Started("b", 1), coretest.Started("c", 2), coretest.Done("c"))
	tests := []struct {
		name     string
		taskID   string
		attempt  int
		exitCode *int
		errText  string
		want     []string
		wantData string // of the last event
	}{
		{name: "exit 0 is done", taskID: "a", attempt: 1, exitCode: &zero, want: []string{"task.done a"}},
		{name: "non-zero exit fails", taskID: "b", attempt: 1, exitCode: &one, want: []string{"task.failed b"}, wantData: `{"exit_code":1}`},
		{name: "killed fails", taskID: "b", attempt: 1, errText: "signal: killed", want: []string{"task.failed b"}, wantData: `{"error":"signal: killed"}`},
		{name: "done task stays done", taskID: "c", attempt: 2, exitCode: &one},
		{name: "exit of another attempt", taskID: "b", attempt: 2, exitCode: &one},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := b.Tasks.Get(tt.taskID).DecideExit(tt.attempt, tt.exitCode, tt.errText)
			if got := coretest.TypesAndTaskIDs(events); !slices.Equal(got, tt.want) {
				t.Errorf("DecideExit = %v, want %v", got, tt.want)
			}
			if len(events) > 0 && string(events[len(events)-1].Data) != tt.wantData {
				t.Errorf("data = %s, want %s", events[len(events)-1].Data, tt.wantData)
			}
		})
	}
}

// A task holding A that requests C and B concurrently could, once C is
// granted, wait for B while another task holds B and waits for C. Allowing
// one waiting request per task rules this out (§4.4, §9.3).
func TestTaskAcquirePreventsConcurrentWaitCycle(t *testing.T) {
	c := coretest.Declarations(1, config.Resource{Name: "a", Capacity: 1}, config.Resource{Name: "b", Capacity: 1}, config.Resource{Name: "c", Capacity: 1})
	b, _ := coretest.Replay(t, append([]event.Event{coretest.Applied(coretest.Task("t")), coretest.Started("t", 1), coretest.Requested("t", "a"), coretest.Granted("t", 3, "a"), coretest.Requested("t", "c")}, coretest.Loaded(c)...)...)
	if _, err := b.Acquire(b.Tasks.Get("t"), coretest.Token("t", 1), []string{"b"}); err == nil {
		t.Error("second concurrent request accepted")
	}
}
