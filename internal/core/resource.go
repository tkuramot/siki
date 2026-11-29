package core

import (
	"slices"
	"time"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
)

// Request is a waiting resource request, identified by the seq of its
// resource.requested event.
type Request struct {
	Seq       int64
	TaskID    string
	Attempt   int
	Resources []string
	Since     time.Time
}

// Holders returns the holdings of the resource, in priority order.
func (ts *Tasks) Holders(resource string) []Holding {
	var hs []Holding
	for _, t := range ts.list {
		for _, h := range t.Holdings {
			if h.Resource == resource {
				hs = append(hs, h)
			}
		}
	}
	return hs
}

// Waiters returns the waiting requests that include the resource, in grant
// order: tasks earlier in priority order first (§4.4).
func (ts *Tasks) Waiters(resource string) []Request {
	var reqs []Request
	for _, t := range ts.list {
		if t.WaitingRequest != nil && slices.Contains(t.WaitingRequest.Resources, resource) {
			reqs = append(reqs, *t.WaitingRequest)
		}
	}
	return reqs
}

// decideGrants returns a grant for each waiting request that can be granted
// in full, in grant order. A request that cannot be granted yet does not
// block later ones; a resource the task already holds takes no further unit.
func (ts *Tasks) decideGrants(cfg *config.Config) []event.Event {
	granting := map[string]int{} // units granted by this decision, not yet in any Holdings
	full := func(resource string) bool {
		return len(ts.Holders(resource))+granting[resource] >= cfg.Capacity(resource)
	}
	var decisions []event.Event
	for _, t := range ts.list {
		r := t.WaitingRequest
		if r == nil {
			continue
		}
		// One waiting request per task, so no grant in this loop changes what t holds.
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

// Outcome reports whether the request appended at seq is still waiting and,
// if not, whether it was granted rather than dropped.
func (b *Board) Outcome(seq int64) (waiting, granted bool) {
	return b.Tasks.waitingRequester(seq) != nil, b.granted[seq]
}

// Withdraw records that an interrupted acquire gave up the request appended
// at seq. A request no longer waiting needs nothing.
func (b *Board) Withdraw(seq int64) []event.Event {
	t := b.Tasks.waitingRequester(seq)
	if t == nil {
		return nil
	}
	return t.fact(event.ResourceWithdrawn, event.ResourcesData{Resources: t.WaitingRequest.Resources, RequestSeq: seq})
}

// waitingRequester returns the task whose waiting request was appended at seq, or nil.
func (ts *Tasks) waitingRequester(seq int64) *Task {
	for _, t := range ts.list {
		if t.WaitingRequest != nil && t.WaitingRequest.Seq == seq {
			return t
		}
	}
	return nil
}
