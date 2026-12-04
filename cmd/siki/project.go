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
	fmt.Fprintf(a.stdout, "project %s: %s (state in %s)\n", p.Name, p.ConfigPath, p.StateDir)
	return nil
}

// projectLoad makes the milestones, resources, and limits of siki.yaml those
// in effect and prints the keys that changed (§8, D22).
func (a *app) projectLoad(ctx context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	p, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	cfg, err := p.ReadConfig()
	if err != nil {
		return err
	}
	var keys []string
	_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		var events []event.Event
		var err error
		keys, events, err = b.Load(cfg.Declarations)
		return events, err
	})
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		fmt.Fprintln(a.stdout, "no changes")
		return nil
	}
	fmt.Fprintf(a.stdout, "loaded %s\n", strings.Join(keys, ", "))
	return nil
}

// warnUnloaded warns people that siki.yaml declares what is not in effect
// until siki project load (§8).
func (a *app) warnUnloaded(cfg *config.Config, b *core.Board) {
	if keys := cfg.ChangedKeys(&b.Declared); len(keys) > 0 {
		fmt.Fprintf(a.stderr, "warning: %s in siki.yaml not in effect; run siki project load\n", strings.Join(keys, ", "))
	}
}

// projectApply makes a plan file the plan and prints the diff; with --json
// also the plan_seq it was taken against and that of the applied plan (§4.6).
func (a *app) projectApply(ctx context.Context, cmd *cli.Command) error {
	pos, err := positional(cmd, 1, 1)
	if err != nil {
		return err
	}
	opts := core.ApplyOptions{AllowRemove: cmd.Bool("allow-remove"), AllowRestore: cmd.Bool("allow-restore")}
	if cmd.IsSet("base-seq") {
		seq := cmd.Int64("base-seq")
		opts.BaseSeq = &seq
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	pl, err := a.readPlan(pos[0])
	if err != nil {
		return err
	}

	var changes []core.Change
	var baseSeq int64
	var planSeq *int64
	if cmd.Bool("dry-run") {
		b, err := st.Read()
		if err != nil {
			return err
		}
		baseSeq = b.PlanSeq
		changes, _, err = b.Apply(pl, opts)
		if err != nil {
			return err
		}
	} else {
		appended, err := st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
			baseSeq = b.PlanSeq
			var events []event.Event
			var err error
			changes, events, err = b.Apply(pl, opts)
			return events, err
		})
		if err != nil {
			return err
		}
		// An unchanged plan appends nothing and leaves plan_seq at base_seq (§4.6).
		planSeq = &baseSeq
		for _, e := range appended {
			if e.Type == event.PlanApplied {
				planSeq = &e.Seq
			}
		}
	}
	v := applyView(baseSeq, changes, planSeq)
	if cmd.Bool("json") {
		return printJSON(a.stdout, v)
	}
	for _, ch := range v.Changes {
		fmt.Fprintln(a.stdout, changeText(ch))
	}
	switch {
	case v.PlanSeq == nil:
		fmt.Fprintf(a.stdout, "dry run against plan_seq %d\n", v.BaseSeq)
	case *v.PlanSeq == v.BaseSeq:
		fmt.Fprintf(a.stdout, "no changes; plan_seq %d\n", v.BaseSeq)
	default:
		fmt.Fprintf(a.stdout, "plan_seq %d -> %d\n", v.BaseSeq, *v.PlanSeq)
	}
	return nil
}

// readPlan parses a plan file, relative to the working directory.
func (a *app) readPlan(path string) (plan.Plan, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.cwd, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return plan.Plan{}, err
	}
	pl, err := plan.Parse(data)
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
	cfg, err := p.ReadConfig()
	if err != nil {
		return err
	}
	b, err := st.Read()
	if err != nil {
		return err
	}
	a.warnUnloaded(cfg, b)
	return runloop.Run(ctx, p, cfg, st, runloop.Options{PollInterval: a.poll})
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

// projectShow prints one line per task for people: state, reached
// milestones, and what it waits for. With --json it prints the project (§6.3).
func (a *app) projectShow(_ context.Context, cmd *cli.Command) error {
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
	// The board is shown whatever state siki.yaml is in: it may be mid-edit (§8).
	if cfg, err := p.ReadConfig(); err != nil {
		fmt.Fprintf(a.stderr, "warning: %v\n", err)
	} else {
		a.warnUnloaded(cfg, b)
	}
	v := projectView(p, b)
	if cmd.Bool("json") {
		return printJSON(a.stdout, v)
	}
	if v.Paused {
		fmt.Fprintln(a.stdout, "project paused")
	}
	w := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TASK\tSTATE\tMILESTONES\tWAITING FOR")
	for _, t := range v.Tasks {
		state := string(t.State)
		if !t.InPlan {
			state += " (history)"
		}
		if t.Priority == "high" {
			state += " (high)"
		}
		waits := make([]string, len(t.WaitingFor))
		for i, wt := range t.WaitingFor {
			waits[i] = waitText(wt)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.ID, state, orDash(t.Milestones), strings.Join(waits, "; "))
	}
	return w.Flush()
}

// changeText formats a change as one line of the diff, for people.
func changeText(ch changeJSON) string {
	if len(ch.Fields) == 0 {
		return fmt.Sprintf("%-10s %s", ch.Kind, ch.TaskID)
	}
	return fmt.Sprintf("%-10s %s (%s)", ch.Kind, ch.TaskID, strings.Join(ch.Fields, ", "))
}

func orDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ",")
}
