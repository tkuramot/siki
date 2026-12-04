package main

import (
	"encoding/json"
	"io"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
)

// The views below are built once per command and rendered either as JSON,
// the public contract (§6.3, §11.1), or as text for people, so the text never
// shows what the JSON lacks (D14). Fields are only added, and the attempt
// token is never among them. Wire values of states, kinds, and fields are
// mapped here rather than taken from core, so renaming a core constant cannot
// break the contract. Deps, title, and vars keep the plan file's shape, so a
// plan read from project show can be applied again.

type taskJSON struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Priority    string            `json:"priority"`
	InPlan      bool              `json:"in_plan"`
	State       string            `json:"state"`
	Attempt     int               `json:"attempt"`
	Deps        []plan.Dep        `json:"deps"`
	Milestones  []string          `json:"milestones"`
	Resources   []heldJSON        `json:"resources"` // held
	Vars        map[string]string `json:"vars"`
	Outputs     map[string]string `json:"outputs"`
	WaitingFor  []waitJSON        `json:"waiting_for"`
	ExitCode    *int              `json:"exit_code,omitempty"`
	Error       string            `json:"error,omitempty"`
	PipelineLog string            `json:"pipeline_log,omitempty"`
}

// heldJSON is a resource as the task that holds it sees it.
type heldJSON struct {
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
}

// waitJSON is one entry of waiting_for; kind decides which other fields are
// set (§6.3). For a wait on a dependency, task_id and milestone copy the deps entry.
type waitJSON struct {
	Kind      string     `json:"kind"`
	TaskID    string     `json:"task_id,omitempty"`
	Milestone string     `json:"milestone,omitempty"`
	Depth     int        `json:"depth,omitempty"`
	Resources []string   `json:"resources,omitempty"`
	Since     *time.Time `json:"since,omitempty"` // when the resource request was made
}

type projectJSON struct {
	Name       string         `json:"name"`
	Paused     bool           `json:"paused"`
	PlanSeq    int64          `json:"plan_seq"`
	LastSeq    int64          `json:"last_seq"`
	Milestones []string       `json:"milestones"` // in effect (D22)
	Limits     limitsJSON     `json:"limits"`     // in effect (D22)
	Tasks      []taskJSON     `json:"tasks"`
	Resources  []resourceJSON `json:"resources"` // in effect (D22)
}

// limitsJSON is the limits in effect, defaults applied.
type limitsJSON struct {
	SpeculationDepth int `json:"speculation_depth"`
}

type resourceJSON struct {
	Name     string       `json:"name"`
	Capacity int          `json:"capacity"`
	Reserved int          `json:"reserved"` // units only high-priority tasks may take (§4.4)
	Holders  []holderJSON `json:"holders"`
	Waiters  []waiterJSON `json:"waiters"` // in grant order
}

type holderJSON struct {
	TaskID  string    `json:"task_id"`
	Attempt int       `json:"attempt"`
	Since   time.Time `json:"since"`
}

type waiterJSON struct {
	TaskID  string    `json:"task_id"`
	Attempt int       `json:"attempt"`
	Since   time.Time `json:"since"`
}

type applyJSON struct {
	BaseSeq int64        `json:"base_seq"`           // the plan_seq the diff was taken against
	PlanSeq *int64       `json:"plan_seq,omitempty"` // of the plan.applied appended; absent with --dry-run
	Changes []changeJSON `json:"changes"`
}

type changeJSON struct {
	TaskID string   `json:"task_id"`
	Kind   string   `json:"kind"`
	Fields []string `json:"fields"`
}

func taskView(p *project.Project, b *core.Board, t *core.Task) taskJSON {
	v := taskJSON{
		ID:         t.ID,
		Title:      t.Title,
		Priority:   priorityName(t.Priority),
		InPlan:     t.InPlan,
		State:      taskState(t.State),
		Attempt:    t.Attempt,
		Deps:       nonNil(t.Deps),
		Milestones: nonNil(t.Milestones),
		Resources:  []heldJSON{},
		Vars:       t.Vars,
		Outputs:    t.Outputs,
		WaitingFor: []waitJSON{},
	}
	for _, h := range t.Holdings {
		v.Resources = append(v.Resources, heldJSON{Name: h.Resource, Since: h.Since})
	}
	if v.Vars == nil {
		v.Vars = map[string]string{}
	}
	if v.Outputs == nil {
		v.Outputs = map[string]string{}
	}
	for _, w := range b.Waits(t) {
		wv := waitJSON{
			Kind: waitKind(w.Kind), TaskID: w.TaskID, Milestone: w.Milestone, Depth: w.Depth, Resources: w.Resources,
		}
		if w.Kind == core.WaitResource && t.WaitingRequest != nil {
			wv.Since = &t.WaitingRequest.Since
		}
		v.WaitingFor = append(v.WaitingFor, wv)
	}
	if t.State == core.Failed {
		v.ExitCode, v.Error = t.ExitCode, t.Error
	}
	if t.Attempt > 0 {
		v.PipelineLog = p.StateDir.PipelineLogFile(t.ID, t.Attempt)
	}
	return v
}

func taskState(s core.TaskState) string {
	switch s {
	case core.Pending:
		return "pending"
	case core.Active:
		return "active"
	case core.Done:
		return "done"
	case core.Failed:
		return "failed"
	}
	return string(s)
}

func priorityName(p plan.Priority) string {
	switch p {
	case plan.Normal:
		return "normal"
	case plan.High:
		return "high"
	}
	return string(p)
}

func waitKind(k core.WaitKind) string {
	switch k {
	case core.WaitPaused:
		return "pause"
	case core.WaitDepDone, core.WaitMilestone:
		// One kind with the shape of a deps entry: milestone is absent for an edge on done.
		return "dependency"
	case core.WaitDepth:
		return "speculation_depth"
	case core.WaitResource:
		return "resource"
	}
	return string(k)
}

func projectView(p *project.Project, b *core.Board) projectJSON {
	v := projectJSON{
		Name:       p.Name,
		Paused:     b.Paused,
		PlanSeq:    b.PlanSeq,
		LastSeq:    b.LastSeq,
		Milestones: nonNil(b.Declared.Milestones),
		Limits:     limitsJSON{SpeculationDepth: b.Declared.Limits.SpeculationDepth},
		Tasks:      []taskJSON{},
		Resources:  resourceViews(b),
	}
	for _, t := range b.Tasks.All() {
		v.Tasks = append(v.Tasks, taskView(p, b, t))
	}
	return v
}

// resourceViews returns the resources in effect. A held resource that a load
// dropped shows only on its task (§4.4).
func resourceViews(b *core.Board) []resourceJSON {
	vs := []resourceJSON{}
	for _, r := range b.Declared.Resources {
		v := resourceJSON{Name: r.Name, Capacity: r.Capacity, Reserved: r.Reserved, Holders: []holderJSON{}, Waiters: []waiterJSON{}}
		for _, h := range b.Tasks.Holders(r.Name) {
			v.Holders = append(v.Holders, holderJSON{TaskID: h.TaskID, Attempt: h.Attempt, Since: h.Since})
		}
		// A task has at most one waiting request (§4.4).
		for _, req := range b.Tasks.Waiters(r.Name) {
			v.Waiters = append(v.Waiters, waiterJSON{TaskID: req.TaskID, Attempt: req.Attempt, Since: req.Since})
		}
		vs = append(vs, v)
	}
	return vs
}

func applyView(baseSeq int64, changes []core.Change, planSeq *int64) applyJSON {
	v := applyJSON{BaseSeq: baseSeq, PlanSeq: planSeq, Changes: []changeJSON{}}
	for _, ch := range changes {
		cv := changeJSON{TaskID: ch.TaskID, Kind: changeKind(ch.Kind), Fields: []string{}}
		for _, f := range ch.Fields {
			cv.Fields = append(cv.Fields, changeField(f))
		}
		v.Changes = append(v.Changes, cv)
	}
	return v
}

func changeField(f core.ChangeField) string {
	switch f {
	case core.FieldTitle:
		return "title"
	case core.FieldPriority:
		return "priority"
	case core.FieldDeps:
		return "deps"
	case core.FieldVars:
		return "vars"
	}
	return string(f)
}

func changeKind(k core.ChangeKind) string {
	switch k {
	case core.ChangeAdded:
		return "add"
	case core.ChangeModified:
		return "modify"
	case core.ChangeRestored:
		return "restore"
	case core.ChangeRemoved:
		return "remove"
	}
	return string(k)
}

// printJSON prints v as one line of JSON.
func printJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
