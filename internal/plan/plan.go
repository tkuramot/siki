// Package plan parses plan files and checks the rules a plan must satisfy on
// its own: well-formed IDs and keys, unique IDs, and no dependency cycles
// (§4.1, §4.6). Rules that depend on the log, such as which tasks exist and
// which milestones are declared, are checked by core.Board.Apply.
package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/tkuramot/siki/internal/name"
)

// Plan is the desired set of tasks. Their order is kept for display only.
type Plan struct {
	Tasks []Task `json:"tasks" yaml:"tasks"`
}

// Task is one task as the plan defines it.
type Task struct {
	ID       string            `json:"id" yaml:"id"`
	Title    string            `json:"title" yaml:"title"`
	Priority Priority          `json:"priority" yaml:"priority"`
	Deps     []Dep             `json:"deps" yaml:"deps"`
	Vars     map[string]string `json:"vars" yaml:"vars"`
}

// Priority is how urgent a task is. It decides only resource grants (§4.4, D23).
type Priority string

// Priorities.
const (
	Normal Priority = "normal"
	High   Priority = "high"
)

// MarshalJSON writes every field, empty ones as "", [], and {}, so the plan
// in plan.applied has the shape of a task in siki task show --json (D14).
func (t Task) MarshalJSON() ([]byte, error) {
	type task Task
	if t.Deps == nil {
		t.Deps = []Dep{}
	}
	if t.Vars == nil {
		t.Vars = map[string]string{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// The plan is committed in plan.applied, where --match reads & < > as written (§5.4).
	enc.SetEscapeHTML(false)
	if err := enc.Encode(task(t)); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Dep is a dependency edge. An empty Milestone waits for the dependency to be done (§4.3).
type Dep struct {
	TaskID    string `json:"task_id"`
	Milestone string `json:"milestone,omitempty"`
}

// UnmarshalYAML accepts a bare task ID or a {task_id, milestone} mapping.
func (d *Dep) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		d.TaskID = n.Value
		return nil
	case yaml.MappingNode:
		// node.Decode does not inherit KnownFields, so unknown keys are checked here.
		for i := 0; i < len(n.Content); i += 2 {
			key, val := n.Content[i].Value, n.Content[i+1].Value
			switch key {
			case "task_id":
				d.TaskID = val
			case "milestone":
				d.Milestone = val
			default:
				return fmt.Errorf("line %d: unknown dependency key %q", n.Content[i].Line, key)
			}
		}
		return nil
	default:
		return fmt.Errorf("line %d: dependency must be a task ID or a mapping", n.Line)
	}
}

// Parse decodes a plan file and validates it.
func Parse(data []byte) (Plan, error) {
	var p Plan
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
		return Plan{}, fmt.Errorf("parse plan: %w", err)
	}
	if err := checkSingleDocument(dec); err != nil {
		return Plan{}, fmt.Errorf("parse plan: %w", err)
	}
	p = p.WithDefaults()
	if err := p.Validate(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// WithDefaults returns p with each priority left out set to Normal. Plan files
// and plan.applied are read through it, so a field that a plan leaves out, or
// that a later version adds, keeps its default (§11.1).
func (p Plan) WithDefaults() Plan {
	tasks := make([]Task, len(p.Tasks))
	for i, t := range p.Tasks {
		if t.Priority == "" {
			t.Priority = Normal
		}
		tasks[i] = t
	}
	return Plan{Tasks: tasks}
}

// Validate checks the rules a plan must satisfy regardless of project state.
func (p Plan) Validate() error {
	ids := make(map[string]bool, len(p.Tasks))
	for _, t := range p.Tasks {
		if !name.Valid(t.ID) {
			return fmt.Errorf("task %q: ID must match [a-z0-9-]+", t.ID)
		}
		if ids[t.ID] {
			return fmt.Errorf("task %s: duplicate ID", t.ID)
		}
		ids[t.ID] = true
		switch t.Priority {
		case Normal, High:
		default:
			return fmt.Errorf("task %s: priority %q must be normal or high", t.ID, t.Priority)
		}
		for k := range t.Vars {
			if !name.ValidKey(k) {
				return fmt.Errorf("task %s: var key %q must match [a-z0-9_-]+", t.ID, k)
			}
		}
		for _, d := range t.Deps {
			if d.TaskID == t.ID {
				return fmt.Errorf("task %s: depends on itself", t.ID)
			}
			if !name.Valid(d.TaskID) {
				return fmt.Errorf("task %s: dependency %q must match [a-z0-9-]+", t.ID, d.TaskID)
			}
			if d.Milestone != "" && !name.Valid(d.Milestone) {
				return fmt.Errorf("task %s: milestone %q must match [a-z0-9-]+", t.ID, d.Milestone)
			}
		}
	}
	return p.checkCycles()
}

// checkCycles rejects dependency cycles among the plan's tasks. Dependencies
// outside the plan are done history tasks (checked by core.Board.Apply), so they
// cannot be part of a cycle.
func (p Plan) checkCycles() error {
	deps := make(map[string][]Dep, len(p.Tasks))
	for _, t := range p.Tasks {
		deps[t.ID] = t.Deps
	}
	const (
		visiting = 1
		visited  = 2
	)
	mark := make(map[string]int, len(p.Tasks))
	var visit func(id string, path []string) error
	visit = func(id string, path []string) error {
		switch mark[id] {
		case visiting:
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(path, id), " -> "))
		case visited:
			return nil
		}
		mark[id] = visiting
		for _, d := range deps[id] {
			if err := visit(d.TaskID, append(path, id)); err != nil {
				return err
			}
		}
		mark[id] = visited
		return nil
	}
	for _, t := range p.Tasks {
		if err := visit(t.ID, nil); err != nil {
			return err
		}
	}
	return nil
}

// checkSingleDocument rejects documents after the first, which Decode would
// otherwise ignore without a word.
func checkSingleDocument(dec *yaml.Decoder) error {
	switch err := dec.Decode(new(yaml.Node)); {
	case err == nil:
		return errors.New("more than one document")
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err
	}
}
