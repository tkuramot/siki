package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/plan"
)

// The JSON printed by siki task get and siki project get is a public
// contract (§6.3, §11.1): fields are only added, and the attempt token is
// never among them.

type taskJSON struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	InPlan     bool              `json:"in_plan"`
	State      core.TaskState    `json:"state"`
	Attempt    int               `json:"attempt"`
	Deps       []plan.Dep        `json:"deps"`
	Milestones []string          `json:"milestones"`
	Resources  []string          `json:"resources"`
	Vars       map[string]string `json:"vars"`
	Outputs    map[string]string `json:"outputs"`
}

type projectJSON struct {
	Name      string         `json:"name"`
	Paused    bool           `json:"paused"`
	PlanSeq   int64          `json:"plan_seq"`
	Tasks     []taskJSON     `json:"tasks"`
	Resources []resourceJSON `json:"resources"`
}

type resourceJSON struct {
	Name     string   `json:"name"`
	Capacity int      `json:"capacity"`
	Holders  []string `json:"holders"`
	Waiters  []string `json:"waiters"` // in grant order
}

func taskView(t *core.Task) taskJSON {
	v := taskJSON{
		ID:         t.ID,
		Title:      t.Title,
		InPlan:     t.InPlan,
		State:      t.State,
		Attempt:    t.Attempt,
		Deps:       nonNil(t.Deps),
		Milestones: nonNil(t.Milestones),
		Resources:  []string{},
		Vars:       t.Vars,
		Outputs:    t.Outputs,
	}
	for _, h := range t.Holdings {
		v.Resources = append(v.Resources, h.Resource)
	}
	if v.Vars == nil {
		v.Vars = map[string]string{}
	}
	if v.Outputs == nil {
		v.Outputs = map[string]string{}
	}
	return v
}

func projectView(cfg *config.Config, s *core.State) projectJSON {
	v := projectJSON{
		Name:      cfg.Name,
		Paused:    s.Paused,
		PlanSeq:   s.PlanSeq,
		Tasks:     []taskJSON{},
		Resources: []resourceJSON{},
	}
	for _, t := range s.Tasks.All() {
		v.Tasks = append(v.Tasks, taskView(t))
	}
	for _, r := range cfg.Resources {
		v.Resources = append(v.Resources, resourceJSON{
			Name:     r.Name,
			Capacity: r.Capacity,
			Holders:  holderIDs(s.Tasks.Holders(r.Name)),
			Waiters:  waiterIDs(s.Queue.For(r.Name, &s.Tasks)),
		})
	}
	return v
}

func holderIDs(hs []core.Holding) []string {
	ids := []string{}
	for _, h := range hs {
		ids = append(ids, h.TaskID)
	}
	return ids
}

// waiterIDs lists the requesting tasks; a task has at most one waiting request (§4.4).
func waiterIDs(reqs []core.Request) []string {
	ids := []string{}
	for _, r := range reqs {
		ids = append(ids, r.TaskID)
	}
	return ids
}

// printGet prints v as JSON, or the value at the dot-separated path: strings
// raw, anything else as JSON. A missing path prints def if it is not nil,
// and is an error otherwise (§6.3).
func printGet(w io.Writer, v any, path string, def *string) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if path == "" {
		return writeLine(w, data)
	}

	var cur any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&cur); err != nil {
		return err
	}
	for _, key := range strings.Split(path, ".") {
		next, ok := child(cur, key)
		if !ok {
			if def != nil {
				_, err := fmt.Fprintln(w, *def)
				return err
			}
			return fmt.Errorf("path %s: no %q", path, key)
		}
		cur = next
	}
	if s, ok := cur.(string); ok {
		_, err := fmt.Fprintln(w, s)
		return err
	}
	data, err = json.Marshal(cur)
	if err != nil {
		return err
	}
	return writeLine(w, data)
}

// child returns the member key of an object, or the element at index key of an array.
func child(v any, key string) (any, bool) {
	switch v := v.(type) {
	case map[string]any:
		c, ok := v[key]
		return c, ok
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(v) {
			return nil, false
		}
		return v[i], true
	}
	return nil, false
}

func writeLine(w io.Writer, data []byte) error {
	_, err := w.Write(append(data, '\n'))
	return err
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
