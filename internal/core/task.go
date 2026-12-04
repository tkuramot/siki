package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/name"
	"github.com/tkuramot/siki/internal/plan"
)

// TaskState is where a task is in its lifecycle (§4.2).
type TaskState string

// Task states.
const (
	Pending TaskState = "pending"
	Active  TaskState = "active"
	Done    TaskState = "done"
	Failed  TaskState = "failed"
)

// Task is one task as replayed from the log. Its methods hold the rules
// decided by this task alone: validating the writes of its pipeline, a
// retry, and run's decision on its pipeline's exit. Each returns the events
// to append.
type Task struct {
	ID             string
	Title          string
	Priority       plan.Priority
	InPlan         bool // false for history (§4.6)
	State          TaskState
	Attempt        int    // 0 before the first start
	TokenHash      string `json:"-"` // hash of the current attempt's token (§6.1)
	Deps           []plan.Dep
	Vars           map[string]string
	Outputs        map[string]string
	Milestones     []string  // reached in the current attempt
	Holdings       []Holding // resources held, in grant order
	WaitingRequest *Request  // the current pipeline's request not granted yet; only while active, one at most (§4.4)
	ExitCode       *int      // of the last failed attempt, if it had one
	Error          string    // why the last failed attempt has no exit code
}

// Holding is a resource held by a task.
type Holding struct {
	TaskID   string
	Resource string
	Attempt  int
	Since    time.Time
}

// Request is a waiting resource request, identified by the seq of its
// resource.requested event.
type Request struct {
	Seq       int64
	TaskID    string
	Attempt   int
	Resources []string
	Since     time.Time
}

// high reports whether the task is of high priority, which goes first for
// resources and may take reserved units (§4.4).
func (t *Task) high() bool { return t.Priority == plan.High }

// Holds reports whether the task holds the resource.
func (t *Task) Holds(resource string) bool {
	return slices.ContainsFunc(t.Holdings, func(h Holding) bool { return h.Resource == resource })
}

// unheld returns the resources the task does not hold, without duplicates.
func (t *Task) unheld(resources []string) []string {
	var need []string
	for _, r := range resources {
		if !t.Holds(r) && !slices.Contains(need, r) {
			need = append(need, r)
		}
	}
	return need
}

// authorize accepts a write only with the current attempt's token while the
// task is active. A rejection names the task and its current attempt (§6.1).
func (t *Task) authorize(token string) error {
	switch {
	case token == "":
		return fmt.Errorf("task %s (attempt %d): SIKI_ATTEMPT_TOKEN is not set", t.ID, t.Attempt)
	case t.State != Active:
		return fmt.Errorf("task %s (attempt %d) is %s, not active", t.ID, t.Attempt, t.State)
	case event.HashToken(token) != t.TokenHash:
		return fmt.Errorf("task %s: the attempt token is not the current attempt's (attempt %d)", t.ID, t.Attempt)
	}
	return nil
}

// event returns an event for the task's current attempt (§5.1).
func (t *Task) event(typ event.Type, data any) []event.Event {
	e := event.New(typ, t.ID, data)
	e.Attempt = t.Attempt
	return []event.Event{e}
}

// SetOutputs validates siki task set.
func (t *Task) SetOutputs(token string, outputs map[string]string) ([]event.Event, error) {
	if err := t.authorize(token); err != nil {
		return nil, err
	}
	for k := range outputs {
		if !name.ValidKey(k) {
			return nil, fmt.Errorf("output key %q must match [a-z0-9_-]+", k)
		}
	}
	return t.event(event.OutputsSet, event.OutputsSetData{Outputs: outputs}), nil
}

// reachMilestone validates siki task milestone against the milestones in
// effect. Reaching a milestone again appends nothing, even one no longer declared.
func (t *Task) reachMilestone(decl *config.Declarations, token, milestone string) ([]event.Event, error) {
	if err := t.authorize(token); err != nil {
		return nil, err
	}
	// Checked before the declaration, so a relaunched pipeline can repeat the step after a load drops it (§4.3).
	if slices.Contains(t.Milestones, milestone) {
		return nil, nil
	}
	if !decl.HasMilestone(milestone) {
		return nil, fmt.Errorf("milestone %q is not declared", milestone)
	}
	return t.event(event.MilestoneReached, event.MilestoneReachedData{Milestone: milestone}), nil
}

// acquire validates siki resource acquire against the resources in effect. Resources the task already holds
// are left out; when that leaves nothing, it appends nothing. New resources
// must all be declared after every held one, and only one request may wait at
// a time, which together rule out deadlock (§4.4).
func (t *Task) acquire(decl *config.Declarations, token string, resources []string) ([]event.Event, error) {
	if err := t.authorize(token); err != nil {
		return nil, err
	}
	if len(resources) == 0 {
		return nil, errors.New("no resource named")
	}
	// Held resources pass even when a load dropped them, so a relaunched pipeline can repeat the step (§4.4).
	need := t.unheld(resources)
	if len(need) == 0 {
		return nil, nil
	}
	if err := decl.CheckDeclared(need); err != nil {
		return nil, err
	}
	if t.WaitingRequest != nil {
		return nil, fmt.Errorf("task %s (attempt %d) already waits for %s; acquire one request at a time (§4.4)",
			t.ID, t.Attempt, strings.Join(t.WaitingRequest.Resources, ", "))
	}
	if r, held, ok := t.outOfOrder(decl, need); ok {
		return nil, fmt.Errorf("task %s (attempt %d): cannot acquire %s while holding %s, which is declared after it (§4.4)",
			t.ID, t.Attempt, r, held)
	}
	return t.event(event.ResourceRequested, event.ResourceRequestedData{Resources: need}), nil
}

// outOfOrder returns a resource of need declared before a resource the task
// holds, if there is one. A held resource no longer declared comes first:
// no task can wait for it (§4.4).
func (t *Task) outOfOrder(decl *config.Declarations, need []string) (resource, held string, ok bool) {
	for _, h := range t.Holdings {
		for _, r := range need {
			if decl.ResourceIndex(r) < decl.ResourceIndex(h.Resource) {
				return r, h.Resource, true
			}
		}
	}
	return "", "", false
}

// release validates siki resource release against the resources in effect. Releasing declared resources the
// task does not hold does nothing, so a relaunched pipeline can repeat it.
func (t *Task) release(decl *config.Declarations, token string, resources []string) ([]event.Event, error) {
	if err := t.authorize(token); err != nil {
		return nil, err
	}
	if len(resources) == 0 {
		return nil, errors.New("no resource named")
	}
	var held []string
	for _, r := range resources {
		switch {
		case !t.Holds(r):
			// A held resource passes even when a load dropped it (§4.4).
			if err := decl.CheckDeclared([]string{r}); err != nil {
				return nil, err
			}
		case !slices.Contains(held, r):
			held = append(held, r)
		}
	}
	if len(held) == 0 {
		return nil, nil
	}
	return t.event(event.ResourceReleased, event.ResourceReleasedData{Resources: held}), nil
}

// Retry validates siki task retry for this task: it must be failed and in the plan (§4.2).
func (t *Task) Retry() ([]event.Event, error) {
	switch {
	case !t.InPlan:
		return nil, fmt.Errorf("task %s is history; add it back to the plan first", t.ID)
	case t.State != Failed:
		return nil, fmt.Errorf("task %s (attempt %d) is %s, not failed", t.ID, t.Attempt, t.State)
	}
	return t.event(event.TaskRetried, nil), nil
}

// DecideExit returns run's decision for the exit of the task's pipeline: done on
// exit code 0, failed otherwise. exitCode is nil when the pipeline was killed,
// could not be started, or could not be continued, and errText then says why;
// otherwise errText is empty. An exit of an attempt that is not the active one
// changes nothing, so a done task stays done (§9.6).
func (t *Task) DecideExit(attempt int, exitCode *int, errText string) []event.Event {
	if t.State != Active || t.Attempt != attempt {
		return nil
	}
	if exitCode != nil && *exitCode == 0 {
		return t.event(event.TaskDone, nil)
	}
	return t.event(event.TaskFailed, event.TaskFailedData{ExitCode: exitCode, Error: errText})
}

// ErrNotFound is returned for a task ID that is in neither the plan nor history.
var ErrNotFound = errors.New("no such task")

// The transitions below are applied by Reduce.

func (t *Task) begin(attempt int, tokenHash string) {
	t.State, t.Attempt, t.TokenHash = Active, attempt, tokenHash
	t.Milestones, t.Holdings, t.WaitingRequest, t.ExitCode, t.Error = nil, nil, nil, nil, ""
}

// relaunch drops the waiting request, which belonged to the killed
// pipeline; holdings belong to the task and stay (§4.4).
func (t *Task) relaunch() { t.WaitingRequest = nil }

func (t *Task) finish(state TaskState) {
	t.State = state
	t.Holdings, t.WaitingRequest = nil, nil
}

// settle drops the waiting request appended at seq, once granted or withdrawn.
func (t *Task) settle(seq int64) {
	if t.WaitingRequest != nil && t.WaitingRequest.Seq == seq {
		t.WaitingRequest = nil
	}
}

// reset returns the task to pending. Outputs persist; milestones belong to the attempt (§4.3).
func (t *Task) reset() {
	t.State, t.TokenHash, t.Milestones = Pending, "", nil
}

func (t *Task) addHoldings(resources []string, since time.Time) {
	for _, r := range resources {
		if !t.Holds(r) {
			t.Holdings = append(t.Holdings, Holding{TaskID: t.ID, Resource: r, Attempt: t.Attempt, Since: since})
		}
	}
}

func (t *Task) dropHoldings(resources []string) {
	t.Holdings = slices.DeleteFunc(t.Holdings, func(h Holding) bool { return slices.Contains(resources, h.Resource) })
}

func (t *Task) mergeOutputs(outputs map[string]string) {
	for k, v := range outputs {
		t.Outputs[k] = v
	}
}

func (t *Task) reach(milestone string) {
	if !slices.Contains(t.Milestones, milestone) {
		t.Milestones = append(t.Milestones, milestone)
	}
}

// changedFields returns which of title, priority, deps, and vars pt changes.
func (t *Task) changedFields(pt plan.Task) []ChangeField {
	var fields []ChangeField
	if t.Title != pt.Title {
		fields = append(fields, FieldTitle)
	}
	if t.Priority != pt.Priority {
		fields = append(fields, FieldPriority)
	}
	if !slices.Equal(t.Deps, pt.Deps) {
		fields = append(fields, FieldDeps)
	}
	if !maps.Equal(t.Vars, pt.Vars) {
		fields = append(fields, FieldVars)
	}
	return fields
}
