package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

// command is the flag set of one command, with the --project flag every command takes.
type command struct {
	fs          *flag.FlagSet
	projectName *string
}

func newCommand(name string) *command {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &command{fs: fs, projectName: fs.String("project", "", "project name")}
}

// parse parses flags anywhere among args, so that `task get . path --default x`
// works, and returns the positional arguments after checking their count
// (maxArgs < 0 means no limit). Everything after "--" is positional.
func (c *command) parse(args []string, minArgs, maxArgs int) ([]string, error) {
	var positional []string
	for len(args) > 0 {
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %s: %v", errUsage, c.fs.Name(), err)
		}
		rest := c.fs.Args()
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		if len(rest) > 0 {
			positional = append(positional, rest[0])
			rest = rest[1:]
		}
		args = rest
	}
	if len(positional) < minArgs || (maxArgs >= 0 && len(positional) > maxArgs) {
		return nil, fmt.Errorf("%w: %s: wrong number of arguments", errUsage, c.fs.Name())
	}
	return positional, nil
}

// isSet reports whether the named flag was given on the command line.
func (c *command) isSet(name string) bool {
	set := false
	c.fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// open resolves the project: --project, else $SIKI_PROJECT, else the nearest siki.yaml (§7).
func (a *app) open(c *command) (*project.Project, *store.Store, error) {
	stateHome, err := project.StateHome(a.getenv)
	if err != nil {
		return nil, nil, err
	}
	projectName := *c.projectName
	if projectName == "" {
		projectName = a.getenv("SIKI_PROJECT")
	}
	p, err := project.Resolve(projectName, a.cwd, stateHome)
	if err != nil {
		return nil, nil, err
	}
	return p, store.Open(p.State, a.now), nil
}

// task resolves a task argument; "." means $SIKI_TASK (§6.3).
func (a *app) task(s *core.State, id string) (*core.Task, error) {
	if id == "." {
		id = a.getenv("SIKI_TASK")
		if id == "" {
			return nil, errors.New("task .: SIKI_TASK is not set")
		}
	}
	return s.Tasks.Lookup(id)
}

// writer returns the task a pipeline writes for and its attempt token, from
// $SIKI_TASK and $SIKI_ATTEMPT_TOKEN (§6.1). The task validates the token.
func (a *app) writer(s *core.State) (*core.Task, string, error) {
	id := a.getenv("SIKI_TASK")
	if id == "" {
		return nil, "", errors.New("SIKI_TASK is not set; only a pipeline writes for its task")
	}
	t, err := s.Tasks.Lookup(id)
	return t, a.getenv("SIKI_ATTEMPT_TOKEN"), err
}
