package core

import (
	"slices"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
)

// Acquire validates siki resource acquire for t. Only one request of a task
// may wait at a time, which is why it needs the Queue as well as t (§4.4).
func (s *State) Acquire(cfg *config.Config, t *Task, token string, resources []string) ([]event.Event, error) {
	var waiting *Request
	if r, ok := s.Queue.TaskRequest(t.ID); ok {
		waiting = &r
	}
	return t.acquire(cfg, token, resources, waiting)
}

// Waiters returns the waiting requests that include the resource, in grant order.
func (s *State) Waiters(resource string) []Request {
	var reqs []Request
	for _, r := range s.grantOrder() {
		if slices.Contains(r.Resources, resource) {
			reqs = append(reqs, r)
		}
	}
	return reqs
}

// grantOrder returns the waiting requests in the order they are granted:
// tasks earlier in priority order first, then by arrival.
func (s *State) grantOrder() []Request {
	rank := make(map[string]int, len(s.Tasks.All()))
	for i, t := range s.Tasks.All() {
		rank[t.ID] = i
	}
	reqs := slices.Clone(s.Queue.All())
	slices.SortStableFunc(reqs, func(a, b Request) int { return rank[a.TaskID] - rank[b.TaskID] })
	return reqs
}

// decideGrants returns a grant for each waiting request that can be granted
// in full, in grant order. A request that cannot be granted yet does not
// block later ones; a resource the task already holds takes no further unit.
func (s *State) decideGrants(cfg *config.Config) []event.Event {
	granting := map[string]int{} // units granted by this decision, not yet in any Holdings
	full := func(resource string) bool {
		return len(s.Tasks.Holders(resource))+granting[resource] >= cfg.Capacity(resource)
	}
	var decisions []event.Event
	for _, r := range s.grantOrder() {
		t := s.Tasks.Get(r.TaskID)
		if t == nil || t.State != Active {
			continue
		}
		// A task has one waiting request at most, so no grant here changes what t holds.
		need := t.unheld(r.Resources)
		if slices.ContainsFunc(need, full) {
			continue
		}
		for _, name := range need {
			granting[name]++
		}
		decisions = append(decisions, event.New(event.ResourceGranted, t.ID,
			event.ResourcesData{Resources: r.Resources, RequestSeq: r.Seq}))
	}
	return decisions
}
