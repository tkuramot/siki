package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
)

// candidate is one suggestion for a positional argument, with an optional
// description the shell shows beside it.
type candidate struct {
	value, desc string
}

// completeArgs returns a ShellComplete that suggests candidates for the next
// positional argument, up to maxArgs of them (maxArgs < 0 means no limit), and
// flags once the word being completed starts with "-". Values already given
// are not suggested again. A candidates error suggests nothing: completion
// must never print an error into the user's command line.
func (a *app) completeArgs(maxArgs int, candidates func(*cli.Command) ([]candidate, error)) cli.ShellCompleteFunc {
	return func(ctx context.Context, cmd *cli.Command) {
		args := cmd.Args().Slice()
		if n := len(args); n > 0 && strings.HasPrefix(args[n-1], "-") {
			cli.DefaultCompleteWithFlags(ctx, cmd)
			return
		}
		if maxArgs >= 0 && len(args) >= maxArgs {
			return
		}
		cs, err := candidates(cmd)
		if err != nil {
			return
		}
		for _, c := range cs {
			if slices.Contains(args, c.value) {
				continue
			}
			// The shell scripts split each line at its first ":" into value and description.
			if c.desc != "" {
				fmt.Fprintf(a.stdout, "%s:%s\n", c.value, strings.Join(strings.Fields(c.desc), " "))
			} else {
				fmt.Fprintln(a.stdout, c.value)
			}
		}
	}
}

// taskCandidates suggests the tasks for which keep returns true, titled.
func (a *app) taskCandidates(keep func(*core.Task) bool) func(*cli.Command) ([]candidate, error) {
	return func(cmd *cli.Command) ([]candidate, error) {
		_, st, err := a.open(cmd)
		if err != nil {
			return nil, err
		}
		b, err := st.Read()
		if err != nil {
			return nil, err
		}
		var cs []candidate
		for _, t := range b.Tasks.All() {
			if keep(t) {
				cs = append(cs, candidate{value: t.ID, desc: t.Title})
			}
		}
		return cs, nil
	}
}

// resourceCandidates suggests the resources declared in siki.yaml.
func (a *app) resourceCandidates(cmd *cli.Command) ([]candidate, error) {
	p, _, err := a.open(cmd)
	if err != nil {
		return nil, err
	}
	var cs []candidate
	for _, r := range p.Config.Resources {
		cs = append(cs, candidate{value: r.Name})
	}
	return cs, nil
}

// configureCompletion adjusts the completion command that cli adds: shown in
// help, since it is how users install completion; without PowerShell, since
// siki is Unix only (§1.2); and failing like the nouns on a missing shell.
func configureCompletion(cmd *cli.Command) {
	cmd.Hidden = false
	cmd.Usage = "print the shell completion script for bash, zsh, or fish"
	cmd.Commands = slices.DeleteFunc(cmd.Commands, func(c *cli.Command) bool { return c.Name == "pwsh" })
	cmd.Action = noVerb
	setUsageError(cmd)
}
