package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
)

const timeLayout = "2006-01-02 15:04:05"

// taskShow prints one task in detail for people, or as JSON with --json (§6.3).
func (a *app) taskShow(_ context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 1)
	if err != nil {
		return err
	}
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	b, err := st.Read()
	if err != nil {
		return err
	}
	t, err := a.lookupTask(b, pos[0])
	if err != nil {
		return err
	}
	v := taskView(p, b, t)
	if cmd.Bool("json") {
		return printJSON(a.stdout, v)
	}

	w := a.stdout
	fmt.Fprintf(w, "task:       %s %s\n", v.ID, v.Title)
	history := ""
	if !v.InPlan {
		history = ", history"
	}
	fmt.Fprintf(w, "state:      %s (attempt %d)%s\n", v.State, v.Attempt, history)
	fmt.Fprintf(w, "priority:   %s\n", v.Priority)
	if v.ExitCode != nil {
		fmt.Fprintf(w, "exit code:  %d\n", *v.ExitCode)
	}
	if v.Error != "" {
		fmt.Fprintf(w, "error:      %s\n", v.Error)
	}
	// The PID is for people only: the pid file is not state, and it outlives a
	// crash of run, so a script could kill a recycled PID (§6.3, D18).
	if t.State == core.Active {
		if pid, ok := p.StateDir.ReadPID(t.ID); ok {
			fmt.Fprintf(w, "pid:        %d\n", pid)
		}
	}
	if v.PipelineLog != "" {
		fmt.Fprintf(w, "log:        %s\n", v.PipelineLog)
	}
	fmt.Fprintln(w, "deps:")
	for _, d := range v.Deps {
		fmt.Fprintf(w, "  %s%s\n", depLabel(d), depStatus(v, d))
	}
	for _, wt := range v.WaitingFor {
		if wt.Kind == "pause" || wt.Kind == "resource" {
			fmt.Fprintf(w, "waiting:    %s\n", waitText(wt))
		}
	}
	fmt.Fprintf(w, "milestones: %s\n", orDash(v.Milestones))
	fmt.Fprintln(w, "resources:")
	for _, h := range v.Resources {
		fmt.Fprintf(w, "  held %s since %s\n", h.Name, h.Since.Format(timeLayout))
	}
	printMap(w, "vars", v.Vars)
	printMap(w, "outputs", v.Outputs)
	return nil
}

func depLabel(d plan.Dep) string {
	if d.Milestone != "" {
		return d.TaskID + " (" + d.Milestone + ")"
	}
	return d.TaskID
}

// depStatus says whether a pending task's dependency holds it back; the
// board says nothing about the dependencies of a task that has started.
func depStatus(v taskJSON, d plan.Dep) string {
	if v.State != "pending" || !v.InPlan {
		return ""
	}
	for _, wt := range v.WaitingFor {
		if wt.TaskID == d.TaskID && wt.Milestone == d.Milestone {
			return ": " + waitText(wt)
		}
	}
	return ": satisfied"
}

// waitText describes a wait for people.
func waitText(w waitJSON) string {
	switch w.Kind {
	case "pause":
		return "project paused"
	case "dependency":
		if w.Milestone != "" {
			return fmt.Sprintf("waits for %s to reach %s", w.TaskID, w.Milestone)
		}
		return fmt.Sprintf("waits for %s to be done", w.TaskID)
	case "speculation_depth":
		return fmt.Sprintf("waits for %s to be done (speculation depth %d)", w.TaskID, w.Depth)
	case "resource":
		return fmt.Sprintf("waits for resource %s since %s", strings.Join(w.Resources, ", "), w.Since.Format(timeLayout))
	}
	return w.Kind
}

func printMap(w io.Writer, label string, m map[string]string) {
	fmt.Fprintf(w, "%s:\n", label)
	for _, k := range slices.Sorted(maps.Keys(m)) {
		fmt.Fprintf(w, "  %s=%s\n", k, m[k])
	}
}

func (a *app) taskSet(ctx context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, -1)
	if err != nil {
		return err
	}
	outputs := map[string]string{}
	for _, kv := range pos {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return usageError(cmd, "%q is not key=value", kv)
		}
		outputs[k] = v
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		t, token, err := a.pipelineTask(b)
		if err != nil {
			return nil, err
		}
		return t.SetOutputs(token, outputs)
	})
	return err
}

func (a *app) taskMilestone(ctx context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 1)
	if err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		t, token, err := a.pipelineTask(b)
		if err != nil {
			return nil, err
		}
		return b.ReachMilestone(t, token, pos[0])
	})
	return err
}

func (a *app) taskRetry(ctx context.Context, cmd *cli.Command) error {
	ids, err := positional(cmd, 1, -1)
	if err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		return b.Retry(ids)
	})
	return err
}
