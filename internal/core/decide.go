package core

import (
	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
)

// Decide returns the decisions run appends for the current state: a start
// for every pending task in the plan with no blockers, then every grantable
// resource request. newToken supplies each new attempt's token.
func (s *State) Decide(cfg *config.Config, newToken func() string) []event.Event {
	var decisions []event.Event
	for _, t := range s.Tasks {
		if t.State == Pending && t.InPlan && len(s.Blockers(cfg, t)) == 0 {
			e := event.New(event.TaskStarted, t.ID, event.StartedData{Attempt: t.Attempt + 1, Token: newToken()})
			decisions = append(decisions, e)
		}
	}
	return append(decisions, s.Queue.grants(cfg, s.Tasks)...)
}

// Relaunches returns a task.relaunched for every active task. run appends
// them on start, before any grant, so that no request of a killed pipeline
// is granted (§6.2).
func (s *State) Relaunches() []event.Event {
	var decisions []event.Event
	for _, t := range s.Tasks {
		if t.State == Active {
			decisions = append(decisions, event.New(event.TaskRelaunched, t.ID, event.RelaunchedData{Attempt: t.Attempt}))
		}
	}
	return decisions
}
