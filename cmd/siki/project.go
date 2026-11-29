package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/runloop"
)

func (a *app) projectInit(_ context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	stateHome, err := project.StateHome(a.getenv)
	if err != nil {
		return err
	}
	p, err := project.Init(a.cwd, stateHome, cmd.Bool("force"))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "project %s: %s (state in %s)\n", p.Config.Name, p.ConfigPath, p.StateDir)
	return nil
}

// projectApply makes a plan file the plan and prints the diff (§4.6).
func (a *app) projectApply(ctx context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 1)
	if err != nil {
		return err
	}
	opts := core.ApplyOptions{AllowRemove: cmd.Bool("allow-remove"), AllowRestore: cmd.Bool("allow-restore")}
	if cmd.IsSet("base") {
		seq := cmd.Int64("base")
		opts.Base = &seq
	}
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	pl, err := a.readPlan(pos[0], p.Config)
	if err != nil {
		return err
	}

	var changes []core.Change
	if cmd.Bool("dry-run") {
		b, err := st.Read()
		if err != nil {
			return err
		}
		changes, _, err = b.Apply(pl, opts)
		if err != nil {
			return err
		}
	} else {
		_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
			var events []event.Event
			var err error
			changes, events, err = b.Apply(pl, opts)
			return events, err
		})
		if err != nil {
			return err
		}
	}
	for _, ch := range changes {
		fmt.Fprintln(a.stdout, ch)
	}
	return nil
}

// readPlan parses a plan file, relative to the working directory.
func (a *app) readPlan(path string, cfg *config.Config) (plan.Plan, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.cwd, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return plan.Plan{}, err
	}
	pl, err := plan.Parse(data, cfg.Milestones)
	if err != nil {
		return plan.Plan{}, fmt.Errorf("%s: %w", path, err)
	}
	return pl, nil
}

func (a *app) projectRun(ctx context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	return runloop.Run(ctx, p, st, runloop.Options{PollInterval: a.poll, Output: a.stderr})
}

func (a *app) projectPause(ctx context.Context, cmd *cli.Command) error {
	return a.appendProjectEvent(ctx, cmd, event.ProjectPaused)
}

func (a *app) projectResume(ctx context.Context, cmd *cli.Command) error {
	return a.appendProjectEvent(ctx, cmd, event.ProjectResumed)
}

func (a *app) appendProjectEvent(ctx context.Context, cmd *cli.Command, typ event.Type) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(*core.Board) ([]event.Event, error) {
		return []event.Event{event.New(typ, "", nil)}, nil
	})
	return err
}

func (a *app) projectGet(_ context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 0, 1)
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
	return printGet(a.stdout, projectView(p.Config, b), arg(pos, 0), defaultValue(cmd))
}

// projectStatus prints one line per task: state, reached milestones, and what it waits for.
func (a *app) projectStatus(_ context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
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
	if b.Paused {
		fmt.Fprintln(a.stdout, "project paused")
	}
	w := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TASK\tSTATE\tMILESTONES\tWAITING FOR")
	for _, t := range b.Tasks.All() {
		state := string(t.State)
		if !t.InPlan {
			state += " (history)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.ID, state, orDash(t.Milestones), joinWaits(b.Waits(p.Config, t)))
	}
	return w.Flush()
}

func joinWaits(waits []core.Wait) string {
	var b strings.Builder
	for i, w := range waits {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(w.String())
	}
	return b.String()
}

func orDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ",")
}

func arg(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return ""
}
