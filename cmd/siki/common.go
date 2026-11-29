package main

import (
	"errors"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

// positional returns the command's positional arguments after checking their
// count (maxArgs < 0 means no limit).
func positional(cmd *cli.Command, minArgs, maxArgs int) ([]string, error) {
	args := cmd.Args().Slice()
	if len(args) < minArgs || (maxArgs >= 0 && len(args) > maxArgs) {
		return nil, usageError(cmd, "wrong number of arguments")
	}
	return args, nil
}

// open resolves the project: --project, else $SIKI_PROJECT, else the nearest siki.yaml (§7).
func (a *app) open(cmd *cli.Command) (*project.Project, *store.Store, error) {
	stateHome, err := project.StateHome(a.getenv)
	if err != nil {
		return nil, nil, err
	}
	projectName := cmd.String("project")
	if projectName == "" {
		projectName = a.getenv("SIKI_PROJECT")
	}
	p, err := project.Resolve(projectName, a.cwd, stateHome)
	if err != nil {
		return nil, nil, err
	}
	return p, store.Open(p.StateDir, a.now), nil
}

// resolveTask resolves a task argument; "." means $SIKI_TASK (§6.3).
func (a *app) resolveTask(s *core.State, id string) (*core.Task, error) {
	if id == "." {
		id = a.getenv("SIKI_TASK")
		if id == "" {
			return nil, errors.New("task .: SIKI_TASK is not set")
		}
	}
	return s.Tasks.Lookup(id)
}

// pipelineTask returns the task a pipeline writes for and its attempt token, from
// $SIKI_TASK and $SIKI_ATTEMPT_TOKEN (§6.1). The task validates the token.
func (a *app) pipelineTask(s *core.State) (*core.Task, string, error) {
	id := a.getenv("SIKI_TASK")
	if id == "" {
		return nil, "", errors.New("SIKI_TASK is not set; only a pipeline writes for its task")
	}
	t, err := s.Tasks.Lookup(id)
	return t, a.getenv("SIKI_ATTEMPT_TOKEN"), err
}

// defaultValue returns --default, or nil if it was not given.
func defaultValue(cmd *cli.Command) *string {
	if !cmd.IsSet("default") {
		return nil
	}
	def := cmd.String("default")
	return &def
}
