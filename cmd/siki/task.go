package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
)

const timeLayout = "2006-01-02 15:04:05"

func (a *app) taskGet(_ context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 2)
	if err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	s, err := st.Read()
	if err != nil {
		return err
	}
	t, err := a.resolveTask(s, pos[0])
	if err != nil {
		return err
	}
	return printGet(a.stdout, taskView(t), arg(pos, 1), defaultValue(cmd))
}

// taskStatus prints one task in detail, for the human.
func (a *app) taskStatus(_ context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 1)
	if err != nil {
		return err
	}
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	s, err := st.Read()
	if err != nil {
		return err
	}
	t, err := a.resolveTask(s, pos[0])
	if err != nil {
		return err
	}

	w := a.stdout
	fmt.Fprintf(w, "task:       %s %s\n", t.ID, t.Title)
	history := ""
	if !t.InPlan {
		history = ", history"
	}
	fmt.Fprintf(w, "state:      %s (attempt %d)%s\n", t.State, t.Attempt, history)
	if t.State == core.Failed && t.ExitCode != nil {
		fmt.Fprintf(w, "exit code:  %d\n", *t.ExitCode)
	}
	if t.State == core.Active {
		if pid, err := os.ReadFile(p.StateDir.PIDFile(t.ID)); err == nil {
			fmt.Fprintf(w, "pid:        %s\n", strings.TrimSpace(string(pid)))
		}
	}
	if t.Attempt > 0 {
		fmt.Fprintf(w, "log:        %s\n", p.StateDir.AttemptLogFile(t.ID, t.Attempt))
	}
	fmt.Fprintln(w, "deps:")
	for _, d := range t.Deps {
		label := d.TaskID
		if d.Milestone != "" {
			label += " (" + d.Milestone + ")"
		}
		status := "satisfied"
		if wait, ok := s.Tasks.DepWait(p.Config, d); ok {
			status = wait.String()
		}
		fmt.Fprintf(w, "  %s: %s\n", label, status)
	}
	fmt.Fprintf(w, "milestones: %s\n", orDash(t.Milestones))
	fmt.Fprintln(w, "resources:")
	for _, h := range t.Holdings {
		fmt.Fprintf(w, "  held       %s since %s\n", h.Resource, h.Since.Format(timeLayout))
	}
	if r, ok := s.Queue.TaskRequest(t.ID); ok {
		fmt.Fprintf(w, "  requested  %s since %s\n", strings.Join(r.Resources, ", "), r.Since.Format(timeLayout))
	}
	printMap(w, "vars", t.Vars)
	printMap(w, "outputs", t.Outputs)
	return nil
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
	_, err = st.Update(ctx, func(s *core.State) ([]event.Event, error) {
		t, token, err := a.pipelineTask(s)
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
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(s *core.State) ([]event.Event, error) {
		t, token, err := a.pipelineTask(s)
		if err != nil {
			return nil, err
		}
		return t.ReachMilestone(p.Config, token, pos[0])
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
	_, err = st.Update(ctx, func(s *core.State) ([]event.Event, error) {
		return s.Retry(ids)
	})
	return err
}
