// Package coretest builds event sequences as siki's commands and run append
// them, for tests of core and of the packages built on it.
package coretest

import (
	"strconv"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

// Task returns a plan task with the given dependencies.
func Task(id string, deps ...plan.Dep) plan.Task {
	return plan.Task{ID: id, Priority: plan.Normal, Deps: deps}
}

// OnDone is a dependency that waits for id to be done.
func OnDone(id string) plan.Dep { return plan.Dep{TaskID: id} }

// OnMilestone is a dependency that waits for id to reach milestone.
func OnMilestone(id, milestone string) plan.Dep { return plan.Dep{TaskID: id, Milestone: milestone} }

// Applied is a plan.applied of the tasks.
func Applied(tasks ...plan.Task) event.Event {
	return event.New(event.PlanApplied, "", event.PlanAppliedData{Plan: plan.Plan{Tasks: tasks}})
}

// Token is the attempt token Started gives the attempt.
func Token(id string, attempt int) string { return id + "-token-" + strconv.Itoa(attempt) }

// Started is a task.started of the attempt, with Token as its token.
func Started(id string, attempt int) event.Event {
	e := event.New(event.TaskStarted, id, event.TaskStartedData{TokenHash: event.HashToken(Token(id, attempt))})
	e.Attempt = attempt
	return e
}

// Relaunched is a task.relaunched of the attempt.
func Relaunched(id string, attempt int) event.Event {
	e := event.New(event.TaskRelaunched, id, nil)
	e.Attempt = attempt
	return e
}

// Reached is a milestone.reached.
func Reached(id, milestone string) event.Event {
	return event.New(event.MilestoneReached, id, event.MilestoneReachedData{Milestone: milestone})
}

// OutputsSet is an outputs.set.
func OutputsSet(id string, outputs map[string]string) event.Event {
	return event.New(event.OutputsSet, id, event.OutputsSetData{Outputs: outputs})
}

// Done is a task.done.
func Done(id string) event.Event { return event.New(event.TaskDone, id, nil) }

// Failed is a task.failed of a killed pipeline.
func Failed(id string) event.Event {
	return event.New(event.TaskFailed, id, event.TaskFailedData{Error: "signal: killed"})
}

// Retried is a task.retried.
func Retried(id string) event.Event { return event.New(event.TaskRetried, id, nil) }

// MilestonesDeclared is a milestone.declared of the milestones.
func MilestonesDeclared(milestones ...string) event.Event {
	return event.New(event.MilestoneDeclared, "", event.MilestoneDeclaredData{Milestones: milestones})
}

// ResourcesDeclared is a resource.declared of the resources.
func ResourcesDeclared(resources ...config.Resource) event.Event {
	return event.New(event.ResourceDeclared, "", event.ResourceDeclaredData{Resources: resources})
}

// LimitsSet is a limits.set with depth as speculation_depth.
func LimitsSet(depth int) event.Event {
	return event.New(event.LimitsSet, "", event.LimitsSetData{Limits: config.Limits{SpeculationDepth: depth}})
}

// Loaded is what siki project load appends to make d the declarations in effect.
func Loaded(d *config.Declarations) []event.Event {
	return []event.Event{MilestonesDeclared(d.Milestones...), ResourcesDeclared(d.Resources...), LimitsSet(d.Limits.SpeculationDepth)}
}

// Paused is a project.paused.
func Paused() event.Event { return event.New(event.ProjectPaused, "", nil) }

// Resumed is a project.resumed.
func Resumed() event.Event { return event.New(event.ProjectResumed, "", nil) }

// Requested is a resource.requested.
func Requested(id string, resources ...string) event.Event {
	return event.New(event.ResourceRequested, id, event.ResourceRequestedData{Resources: resources})
}

// Granted is a resource.granted of the request appended at requestSeq.
func Granted(id string, requestSeq int64, resources ...string) event.Event {
	return event.New(event.ResourceGranted, id, event.ResourceGrantedData{Resources: resources, RequestSeq: requestSeq})
}

// Withdrawn is a resource.withdrawn of the request appended at requestSeq.
func Withdrawn(id string, requestSeq int64, resources ...string) event.Event {
	return event.New(event.ResourceWithdrawn, id, event.ResourceWithdrawnData{Resources: resources, RequestSeq: requestSeq})
}

// Released is a resource.released.
func Released(id string, resources ...string) event.Event {
	return event.New(event.ResourceReleased, id, event.ResourceReleasedData{Resources: resources})
}

// Replay numbers the events as the log would and reduces them.
func Replay(t testing.TB, events ...event.Event) (*core.Board, []event.Event) {
	t.Helper()
	for i := range events {
		events[i].Seq = int64(i + 1)
	}
	b, err := core.Reduce(events)
	if err != nil {
		t.Fatalf("Reduce: %v", err)
	}
	return b, events
}

// Declarations declare the milestones ready and merged and the resources,
// with maxDepth as limits.speculation_depth.
func Declarations(maxDepth int, resources ...config.Resource) *config.Declarations {
	return &config.Declarations{
		Milestones: []string{"ready", "merged"},
		Resources:  resources,
		Limits:     config.Limits{SpeculationDepth: maxDepth},
	}
}

// FixedToken is a token source for Decide that always returns "new-token".
func FixedToken(string) string { return "new-token" }

// TypesAndTaskIDs returns "type task_id" for each event, for comparison.
func TypesAndTaskIDs(events []event.Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, string(e.Type)+" "+e.TaskID)
	}
	return out
}
