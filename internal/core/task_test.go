package core

import (
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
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
		{name: "current attempt", events: []event.Event{started("a", 1)}, token: token("a", 1)},
		{name: "current attempt after relaunch", events: []event.Event{started("a", 1), relaunched("a", 1)}, token: token("a", 1)},
		{name: "no token", events: []event.Event{started("a", 1)}, wantErr: true},
		{name: "not started", token: token("a", 1), wantErr: true},
		{name: "failed attempt before retry", events: []event.Event{started("a", 1), failed("a")}, token: token("a", 1), wantErr: true},
		{name: "earlier attempt after retry", events: []event.Event{started("a", 1), failed("a"), retried("a"), started("a", 2)}, token: token("a", 1), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := replay(t, append([]event.Event{applied(task("a"))}, tt.events...)...)
			if _, err := s.Tasks.Get("a").SetOutputs(tt.token, map[string]string{"ref": "x"}); (err != nil) != tt.wantErr {
				t.Errorf("SetOutputs err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestTaskSetOutputsRejectsMalformedKey(t *testing.T) {
	s, _ := replay(t, applied(task("a")), started("a", 1))
	if _, err := s.Tasks.Get("a").SetOutputs(token("a", 1), map[string]string{"Ref": "x"}); err == nil {
		t.Error("malformed output key accepted")
	}
}

func TestTaskReachMilestone(t *testing.T) {
	s, _ := replay(t, applied(task("a")), started("a", 1), reached("a", "ready"))
	tests := []struct {
		name      string
		milestone string
		wantN     int
		wantErr   bool
	}{
		{name: "undeclared", milestone: "unknown", wantErr: true},
		{name: "already reached", milestone: "ready"},
		{name: "new", milestone: "merged", wantN: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Tasks.Get("a").ReachMilestone(cfg(1), token("a", 1), tt.milestone)
			if (err != nil) != tt.wantErr || len(got) != tt.wantN {
				t.Fatalf("ReachMilestone = %v, %v; want %d events, wantErr %v", decided(got), err, tt.wantN, tt.wantErr)
			}
			if len(got) == 1 && got[0].Attempt != 1 {
				t.Errorf("event attempt = %d, want 1", got[0].Attempt)
			}
		})
	}
}

// Guarantee 3: acquisition in declaration order prevents deadlock (§4.4).
func TestTaskRequest(t *testing.T) {
	c := cfg(1, config.Resource{Name: "open-prs", Capacity: 2}, config.Resource{Name: "staging", Capacity: 1})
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
		{name: "undeclared", request: []string{"db"}, wantErr: true},
		{name: "none", wantErr: true},
		{name: "while another request waits", holding: []string{"open-prs"}, waiting: []string{"staging"}, request: []string{"staging"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := []event.Event{applied(task("a")), started("a", 1)}
			if tt.holding != nil {
				events = append(events, requested("a", tt.holding...), granted("a", 3, tt.holding...))
			}
			if tt.waiting != nil {
				events = append(events, requested("a", tt.waiting...))
			}
			s, _ := replay(t, events...)
			got, err := s.Tasks.Get("a").Request(c, token("a", 1), tt.request, s.Queue.Of("a"))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			var res []string
			if len(got) == 1 {
				var d event.ResourcesData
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
	c := cfg(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 1})
	s, _ := replay(t, applied(task("a")), started("a", 1), requested("a", "agents"), granted("a", 3, "agents"))
	tests := []struct {
		name      string
		resources []string
		wantN     int
		wantErr   bool
	}{
		{name: "not held", resources: []string{"staging"}},
		{name: "held", resources: []string{"agents"}, wantN: 1},
		{name: "undeclared", resources: []string{"db"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Tasks.Get("a").Release(c, token("a", 1), tt.resources)
			if (err != nil) != tt.wantErr || len(got) != tt.wantN {
				t.Errorf("Release = %v, %v; want %d events, wantErr %v", decided(got), err, tt.wantN, tt.wantErr)
			}
		})
	}
}

func TestTaskRetry(t *testing.T) {
	s, _ := replay(t, applied(task("failed"), task("active"), task("pending"), task("dropped")),
		started("failed", 1), failed("failed"), started("active", 1), started("dropped", 1), failed("dropped"),
		applied(task("failed"), task("active"), task("pending")))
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
			if _, err := s.Tasks.Get(tt.id).Retry(); (err != nil) != tt.wantErr {
				t.Errorf("Retry err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Guarantee 6: a done task never changes state.
func TestTaskExited(t *testing.T) {
	zero, one := 0, 1
	s, _ := replay(t, applied(task("a"), task("b"), task("c")), started("a", 1), started("b", 1), started("c", 2), done("c"))
	tests := []struct {
		name     string
		taskID   string
		attempt  int
		exitCode *int
		want     []string
	}{
		{name: "exit 0 is done", taskID: "a", attempt: 1, exitCode: &zero, want: []string{"task.done a"}},
		{name: "non-zero exit fails", taskID: "b", attempt: 1, exitCode: &one, want: []string{"task.failed b"}},
		{name: "killed fails", taskID: "b", attempt: 1, want: []string{"task.failed b"}},
		{name: "done task stays done", taskID: "c", attempt: 2, exitCode: &one},
		{name: "exit of another attempt", taskID: "b", attempt: 2, exitCode: &one},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decided(s.Tasks.Get(tt.taskID).Exited(tt.attempt, tt.exitCode))
			if !slices.Equal(got, tt.want) {
				t.Errorf("Exited = %v, want %v", got, tt.want)
			}
		})
	}
}

// A task holding A that requests C and B concurrently could, once C is
// granted, wait for B while another task holds B and waits for C. Allowing
// one waiting request per task rules this out (§4.4, §9.3).
func TestTaskRequestPreventsConcurrentWaitCycle(t *testing.T) {
	c := cfg(1, config.Resource{Name: "a", Capacity: 1}, config.Resource{Name: "b", Capacity: 1}, config.Resource{Name: "c", Capacity: 1})
	s, _ := replay(t, applied(task("t")), started("t", 1), requested("t", "a"), granted("t", 3, "a"), requested("t", "c"))
	if _, err := s.Tasks.Get("t").Request(c, token("t", 1), []string{"b"}, s.Queue.Of("t")); err == nil {
		t.Error("second concurrent request accepted")
	}
}
