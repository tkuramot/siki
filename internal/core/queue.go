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

// Queue holds the waiting resource requests and decides which can be granted (§4.4).
type Queue struct {
	waiting []Request // in arrival order
	granted map[int64]bool
}

// Outcome reports whether the request appended at seq is still waiting and,
// if not, whether it was granted rather than dropped.
func (q *Queue) Outcome(seq int64) (waiting, granted bool) {
	return slices.ContainsFunc(q.waiting, func(r Request) bool { return r.Seq == seq }), q.granted[seq]
}

// Withdraw records that an interrupted acquire gave up the request appended
// at seq. A request no longer waiting needs nothing.
func (q *Queue) Withdraw(seq int64) []event.Event {
	i := slices.IndexFunc(q.waiting, func(r Request) bool { return r.Seq == seq })
	if i < 0 {
		return nil
	}
	r := q.waiting[i]
	e := event.New(event.ResourceWithdrawn, r.TaskID, event.ResourcesData{Resources: r.Resources, RequestSeq: seq})
	e.Attempt = r.Attempt
	return []event.Event{e}
}

// InGrantOrder returns the waiting requests in the order they are granted:
// tasks earlier in tasks first, then by arrival.
func (q *Queue) InGrantOrder(tasks []*Task) []Request {
	rank := make(map[string]int, len(tasks))
	for i, t := range tasks {
		rank[t.ID] = i
	}
	reqs := slices.Clone(q.waiting)
	slices.SortStableFunc(reqs, func(a, b Request) int { return rank[a.TaskID] - rank[b.TaskID] })
	return reqs
}

// grants returns a grant for each waiting request that can be granted in
// full, in grant order. A request that cannot be granted yet does not block
// later ones; a resource the task already holds takes no further unit.
func (q *Queue) grants(cfg *config.Config, tasks []*Task) []event.Event {
	byID := make(map[string]*Task, len(tasks))
	holders := map[string]int{}
	held := map[string]map[string]bool{}
	for _, t := range tasks {
		byID[t.ID] = t
		held[t.ID] = map[string]bool{}
		for _, h := range t.Holdings {
			holders[h.Resource]++
			held[t.ID][h.Resource] = true
		}
	}

	var decisions []event.Event
	for _, r := range q.InGrantOrder(tasks) {
		t := byID[r.TaskID]
		if t == nil || t.State != Active {
			continue
		}
		var need []string
		for _, name := range r.Resources {
			if !held[t.ID][name] {
				need = append(need, name)
			}
		}
		if !slices.ContainsFunc(need, func(name string) bool { return holders[name] >= cfg.Capacity(name) }) {
			for _, name := range need {
				holders[name]++
				held[t.ID][name] = true
			}
			decisions = append(decisions, event.New(event.ResourceGranted, t.ID,
				event.ResourcesData{Resources: r.Resources, RequestSeq: r.Seq}))
		}
	}
	return decisions
}

// The changes below are applied by Reduce.

func (q *Queue) add(r Request) { q.waiting = append(q.waiting, r) }

// settle removes the request appended at seq, remembering whether it was granted.
func (q *Queue) settle(seq int64, granted bool) {
	q.waiting = slices.DeleteFunc(q.waiting, func(r Request) bool { return r.Seq == seq })
	if granted {
		if q.granted == nil {
			q.granted = map[int64]bool{}
		}
		q.granted[seq] = true
	}
}

// dropTask removes the task's waiting requests; they belong to a pipeline
// that was relaunched or finished (§4.4).
func (q *Queue) dropTask(taskID string) {
	q.waiting = slices.DeleteFunc(q.waiting, func(r Request) bool { return r.TaskID == taskID })
}
