package core

import (
	"strconv"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Helpers that build event sequences as the commands and run would append them.

func applied(tasks ...plan.Task) event.Event {
	return event.New(event.PlanApplied, "", event.PlanData{Plan: plan.Plan{Tasks: tasks}})
}

func task(id string, deps ...plan.Dep) plan.Task { return plan.Task{ID: id, Deps: deps} }
func onDone(id string) plan.Dep                  { return plan.Dep{TaskID: id} }
func onMilestone(id, m string) plan.Dep          { return plan.Dep{TaskID: id, Milestone: m} }

func started(id string, attempt int) event.Event {
	return event.New(event.TaskStarted, id, event.StartedData{Attempt: attempt, Token: token(id, attempt)})
}

func token(id string, attempt int) string { return id + "-token-" + strconv.Itoa(attempt) }

func reached(id, m string) event.Event {
	return event.New(event.MilestoneReached, id, event.MilestoneData{Milestone: m})
}

func relaunched(id string, attempt int) event.Event {
	return event.New(event.TaskRelaunched, id, event.RelaunchedData{Attempt: attempt})
}

func done(id string) event.Event    { return event.New(event.TaskDone, id, nil) }
func failed(id string) event.Event  { return event.New(event.TaskFailed, id, event.FailedData{}) }
func retried(id string) event.Event { return event.New(event.TaskRetried, id, nil) }

func requested(id string, resources ...string) event.Event {
	return event.New(event.ResourceRequested, id, event.ResourcesData{Resources: resources})
}

func granted(id string, requestSeq int64, resources ...string) event.Event {
	return event.New(event.ResourceGranted, id, event.ResourcesData{Resources: resources, RequestSeq: requestSeq})
}

func released(id string, resources ...string) event.Event {
	return event.New(event.ResourceReleased, id, event.ResourcesData{Resources: resources})
}

// replay numbers the events as Log.Update would and reduces them.
func replay(t *testing.T, events ...event.Event) (*State, []event.Event) {
	t.Helper()
	for i := range events {
		events[i].Seq = int64(i + 1)
	}
	s, err := Reduce(events)
	if err != nil {
		t.Fatalf("Reduce: %v", err)
	}
	return s, events
}

func cfg(maxDepth int, resources ...config.Resource) *config.Config {
	return &config.Config{
		Name:                "test",
		Pipeline:            []string{"./pipeline"},
		Milestones:          []string{"ready", "merged"},
		Resources:           resources,
		MaxSpeculationDepth: maxDepth,
	}
}

func fixedToken() string { return "new-token" }

// decided returns "type task" for each event, for comparison.
func decided(events []event.Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, string(e.Type)+" "+e.TaskID)
	}
	return out
}
