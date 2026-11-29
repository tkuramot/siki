package core_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// TestGuarantees drives the core through random interleavings of run's
// decisions, pipeline writes, stale writers, retries, pauses, and restarts of
// run, and checks the guarantees of §9 after every step. It spans every file
// of the package, so it has a file of its own.
func TestGuarantees(t *testing.T) {
	for seed := range 100 {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			sim := newSimulation(t, uint64(seed))
			for range 300 {
				sim.step()
				sim.check()
			}
		})
	}
}

type simulation struct {
	t      *testing.T
	rng    *rand.Rand
	cfg    *config.Config
	events []event.Event
	state  *core.State
	tokens map[string][]string // every token each task was given, by attempt
	done   map[string]map[string]string
	next   int
}

func newSimulation(t *testing.T, seed uint64) *simulation {
	sim := &simulation{
		t:      t,
		rng:    rand.New(rand.NewPCG(seed, 0)),
		cfg:    coretest.Config(1, config.Resource{Name: "agents", Capacity: 1}, config.Resource{Name: "staging", Capacity: 2}),
		tokens: map[string][]string{},
		done:   map[string]map[string]string{},
	}
	// Each task depends on random earlier ones, so the plan is acyclic.
	var p plan.Plan
	for i := range 6 {
		pt := plan.Task{ID: fmt.Sprint("t", i)}
		for j := range i {
			switch sim.rng.IntN(4) {
			case 0:
				pt.Deps = append(pt.Deps, coretest.OnDone(fmt.Sprint("t", j)))
			case 1:
				pt.Deps = append(pt.Deps, coretest.OnMilestone(fmt.Sprint("t", j), "ready"))
			}
		}
		p.Tasks = append(p.Tasks, pt)
	}
	sim.append(coretest.Applied(p.Tasks...))
	return sim
}

func (sim *simulation) append(events ...event.Event) {
	for _, e := range events {
		e.Seq = int64(len(sim.events) + 1)
		sim.events = append(sim.events, e)
	}
	s, err := core.Reduce(sim.events)
	if err != nil {
		sim.t.Fatal(err)
	}
	sim.state = s
}

func (sim *simulation) newToken() string {
	sim.next++
	return fmt.Sprint("token-", sim.next)
}

func (sim *simulation) pick(state core.TaskState) *core.Task {
	var ts []*core.Task
	for _, t := range sim.state.Tasks.All() {
		if t.State == state {
			ts = append(ts, t)
		}
	}
	if len(ts) == 0 {
		return nil
	}
	return ts[sim.rng.IntN(len(ts))]
}

func (sim *simulation) step() {
	s := sim.state
	switch sim.rng.IntN(10) {
	case 0, 1, 2:
		sim.decide()
	case 3:
		sim.append(s.Relaunches()...) // run restarted
	case 4:
		typ := event.ProjectPaused
		if s.Paused {
			typ = event.ProjectResumed
		}
		sim.append(event.New(typ, "", nil))
	case 5:
		if t := sim.pick(core.Failed); t != nil {
			evs, err := t.Retry()
			if err != nil {
				sim.t.Fatal(err)
			}
			sim.append(evs...)
		}
	case 6:
		sim.staleWrite()
	default:
		sim.pipelineStep()
	}
}

// decide appends run's decisions after checking that each start follows the
// rules (guarantees 2 and 4).
func (sim *simulation) decide() {
	s := sim.state
	decisions := s.Decide(sim.cfg, sim.newToken)
	for _, e := range decisions {
		t := s.Tasks.Get(e.TaskID)
		switch e.Type {
		case event.TaskStarted:
			if t.State != core.Pending || s.Paused {
				sim.t.Fatalf("started %s while %s (paused %v)", t.ID, t.State, s.Paused)
			}
			for _, d := range t.Deps {
				dep := s.Tasks.Get(d.TaskID)
				ok := dep.State == core.Done || (d.Milestone != "" && dep.State == core.Active && slices.Contains(dep.Milestones, d.Milestone))
				if !ok {
					sim.t.Fatalf("started %s before its dependency %+v was satisfied", t.ID, d)
				}
			}
			var d event.StartedData
			if err := e.Decode(&d); err != nil {
				sim.t.Fatal(err)
			}
			sim.tokens[t.ID] = append(sim.tokens[t.ID], d.Token)
		case event.ResourceGranted:
			if t.State != core.Active {
				sim.t.Fatalf("granted to %s while %s", t.ID, t.State)
			}
		}
	}
	sim.append(decisions...)
}

// pipelineStep makes the pipeline of a random active task write or exit.
func (sim *simulation) pipelineStep() {
	t := sim.pick(core.Active)
	if t == nil {
		return
	}
	tok := t.Token
	resources := []string{"agents", "staging"}[:1+sim.rng.IntN(2)]
	var evs []event.Event
	var err error
	switch sim.rng.IntN(6) {
	case 0:
		evs, err = t.ReachMilestone(sim.cfg, tok, "ready")
	case 1:
		evs, err = t.SetOutputs(tok, map[string]string{"ref": sim.newToken()})
	case 2:
		evs, _ = t.Request(sim.cfg, tok, resources, sim.state.Queue.Of(t.ID)) // out of order, or while waiting: rightly rejected
	case 3:
		evs, err = t.Release(sim.cfg, tok, resources)
	default:
		code := sim.rng.IntN(2)
		evs = t.Exited(t.Attempt, &code)
	}
	if err != nil {
		sim.t.Fatalf("write by the current attempt of %s rejected: %v", t.ID, err)
	}
	sim.append(evs...)
}

// staleWrite checks that no token but the active attempt's can write:
// neither an earlier attempt's, nor a failed attempt's, nor none (guarantee 5).
func (sim *simulation) staleWrite() {
	for _, t := range sim.state.Tasks.All() {
		for _, tok := range append([]string{""}, sim.tokens[t.ID]...) {
			if t.State == core.Active && tok == t.Token {
				continue
			}
			if _, err := t.SetOutputs(tok, map[string]string{"ref": "stale"}); err == nil {
				sim.t.Fatalf("write to %s (attempt %d, %s) with token %q accepted", t.ID, t.Attempt, t.State, tok)
			}
		}
	}
}

// check verifies the guarantees that hold of every state.
func (sim *simulation) check() {
	s := sim.state
	// Guarantee 3: a resource never has more holders than its capacity.
	for _, r := range sim.cfg.Resources {
		if n := len(s.Tasks.Holders(r.Name)); n > r.Capacity {
			sim.t.Fatalf("%s has %d holders, capacity %d", r.Name, n, r.Capacity)
		}
	}
	for _, t := range s.Tasks.All() {
		// Holdings and requests belong to active tasks only (§4.4).
		if t.State != core.Active && len(t.Holdings) > 0 {
			sim.t.Fatalf("%s is %s and holds %v", t.ID, t.State, t.Holdings)
		}
		// Guarantee 6: a done task never changes state, nor do its outputs.
		if prev, ok := sim.done[t.ID]; ok {
			if t.State != core.Done || !maps.Equal(prev, t.Outputs) {
				sim.t.Fatalf("done task %s changed: %s %v", t.ID, t.State, t.Outputs)
			}
		} else if t.State == core.Done {
			sim.done[t.ID] = maps.Clone(t.Outputs)
		}
	}
	waiting := map[string]bool{}
	for _, r := range s.Queue.InGrantOrder(&s.Tasks) {
		// One waiting request per task, with declaration order, rules out a cycle of waits (§4.4).
		if waiting[r.TaskID] {
			sim.t.Fatalf("%s has two waiting requests", r.TaskID)
		}
		waiting[r.TaskID] = true
		if s.Tasks.Get(r.TaskID).State != core.Active {
			sim.t.Fatalf("request %d of %s waits while the task is %s", r.Seq, r.TaskID, s.Tasks.Get(r.TaskID).State)
		}
	}
}
