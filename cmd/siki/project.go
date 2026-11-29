package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/plan"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/runloop"
)

func (a *app) projectInit(args []string) error {
	c := newCommand("project init")
	force := c.fs.Bool("force", false, "re-point the state directory at this siki.yaml")
	if _, err := c.parse(args, 0, 0); err != nil {
		return err
	}
	stateHome, err := project.StateHome(a.getenv)
	if err != nil {
		return err
	}
	p, err := project.Init(a.cwd, stateHome, *force)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "project %s: %s (state in %s)\n", p.Config.Name, p.ConfigPath, p.State)
	return nil
}

// projectApply makes a plan file the plan and prints the diff (§4.6).
func (a *app) projectApply(ctx context.Context, args []string) error {
	c := newCommand("project apply")
	dryRun := c.fs.Bool("dry-run", false, "print the diff without applying it")
	base := c.fs.String("base", "", "reject unless plan_seq is still this")
	var opts core.ApplyOptions
	c.fs.BoolVar(&opts.AllowRemove, "allow-remove", false, "allow dropping tasks that are not done")
	c.fs.BoolVar(&opts.AllowRestore, "allow-restore", false, "allow bringing history tasks back")
	pos, err := c.parse(args, 1, 1)
	if err != nil {
		return err
	}
	if *base != "" {
		seq, err := strconv.ParseInt(*base, 10, 64)
		if err != nil {
			return fmt.Errorf("%w: --base must be a seq", errUsage)
		}
		opts.Base = &seq
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	pl, err := a.readPlan(pos[0], p.Config)
	if err != nil {
		return err
	}

	var changes []core.Change
	if *dryRun {
		s, err := st.Read()
		if err != nil {
			return err
		}
		changes, _, err = s.Apply(pl, opts)
		if err != nil {
			return err
		}
	} else {
		_, err = st.Update(ctx, func(s *core.State) ([]event.Event, error) {
			var events []event.Event
			var err error
			changes, events, err = s.Apply(pl, opts)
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

func (a *app) projectRun(ctx context.Context, args []string) error {
	c := newCommand("project run")
	if _, err := c.parse(args, 0, 0); err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	return runloop.Run(ctx, p, st, runloop.Options{PollInterval: a.poll, Output: a.stderr})
}

func (a *app) projectPause(ctx context.Context, args []string) error {
	return a.appendProjectEvent(ctx, "project pause", args, event.ProjectPaused)
}

func (a *app) projectResume(ctx context.Context, args []string) error {
	return a.appendProjectEvent(ctx, "project resume", args, event.ProjectResumed)
}

func (a *app) appendProjectEvent(ctx context.Context, name string, args []string, typ event.Type) error {
	c := newCommand(name)
	if _, err := c.parse(args, 0, 0); err != nil {
		return err
	}
	_, st, err := a.open(c)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(*core.State) ([]event.Event, error) {
		return []event.Event{event.New(typ, "", nil)}, nil
	})
	return err
}

func (a *app) projectGet(args []string) error {
	c := newCommand("project get")
	def := c.fs.String("default", "", "value printed for a missing path")
	pos, err := c.parse(args, 0, 1)
	if err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	s, err := st.Read()
	if err != nil {
		return err
	}
	if !c.isSet("default") {
		def = nil
	}
	return printGet(a.stdout, projectView(p.Config, s), at(pos, 0), def)
}

// projectStatus prints one line per task: state, reached milestones, and what it waits for.
func (a *app) projectStatus(args []string) error {
	c := newCommand("project status")
	if _, err := c.parse(args, 0, 0); err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	s, err := st.Read()
	if err != nil {
		return err
	}
	if s.Paused {
		fmt.Fprintln(a.stdout, "project paused")
	}
	w := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TASK\tSTATE\tMILESTONES\tWAITING FOR")
	for _, t := range s.Tasks {
		state := string(t.State)
		if !t.InPlan {
			state += " (history)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.ID, state, orDash(t.Milestones), strings.Join(waitingFor(p.Config, s, t), "; "))
	}
	return w.Flush()
}

// waitingFor describes what a task waits for: its blockers while pending in
// the plan, its resource requests while active.
func waitingFor(cfg *config.Config, s *core.State, t *core.Task) []string {
	var waits []string
	switch {
	case t.State == core.Pending && t.InPlan:
		for _, w := range s.Blockers(cfg, t) {
			waits = append(waits, w.String())
		}
	case t.State == core.Active:
		for _, r := range s.RequestsOf(t.ID) {
			waits = append(waits, "resource "+strings.Join(r.Resources, ", "))
		}
	}
	return waits
}

func orDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ",")
}

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return ""
}
