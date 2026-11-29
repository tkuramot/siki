package core

import (
	"slices"
	"time"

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

// Queue holds the waiting resource requests and how each settled. Which
// request is granted depends on the tasks too, so State decides that (§4.4).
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

// All returns the waiting requests in arrival order. The caller must not modify the slice.
func (q *Queue) All() []Request { return q.waiting }

// TaskRequest returns the task's waiting request, if it has one. A task has
// at most one (§4.4).
func (q *Queue) TaskRequest(taskID string) (Request, bool) {
	i := slices.IndexFunc(q.waiting, func(r Request) bool { return r.TaskID == taskID })
	if i < 0 {
		return Request{}, false
	}
	return q.waiting[i], true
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
