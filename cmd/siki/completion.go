package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
)

// candidate is one suggestion for a positional argument, with an optional
// description the shell shows beside it.
type candidate struct {
	value, desc string
}

// completeArgs returns a ShellComplete that suggests candidates for the next
// positional argument, up to maxArgs of them (maxArgs < 0 means no limit), and
// flags once the word being completed starts with "-". Values already given
// are not suggested again.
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
		a.printCandidates(args, candidates, cmd)
	}
}

// printCandidates prints the candidates not in given, one per line. An error
// suggests nothing: completion must never print an error into the user's
// command line.
func (a *app) printCandidates(given []string, candidates func(*cli.Command) ([]candidate, error), cmd *cli.Command) {
	cs, err := candidates(cmd)
	if err != nil {
		return
	}
	for _, c := range cs {
		if slices.Contains(given, c.value) {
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

// retryable reports whether task retry accepts the task: failed and in the
// plan, since a history task must be added back first (§4.2).
func retryable(t *core.Task) bool { return t.State == core.Failed && t.InPlan }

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

// completeFlagValues makes every command under root suggest the values of a
// flag that ends the command line, such as --project or --type, before its
// own completion. cli completes only flag names, not their values.
func (a *app) completeFlagValues(root *cli.Command) {
	values := map[string]func(*cli.Command) ([]candidate, error){
		"project": a.projectCandidates,
		"type":    eventTypeCandidates,
	}
	var wrap func(*cli.Command)
	wrap = func(cmd *cli.Command) {
		next := cmd.ShellComplete
		if next == nil {
			next = cli.DefaultCompleteWithFlags
		}
		cmd.ShellComplete = func(ctx context.Context, cmd *cli.Command) {
			args := cmd.Args().Slice()
			if n := len(args); n > 0 {
				flag, isFlag := strings.CutPrefix(args[n-1], "--")
				if candidates, found := values[flag]; isFlag && found && declares(cmd, flag) {
					a.printCandidates(nil, candidates, cmd)
					return
				}
			}
			next(ctx, cmd)
		}
		for _, sub := range cmd.Commands {
			wrap(sub)
		}
	}
	wrap(root)
}

// declares reports whether cmd or one of its ancestors declares the flag, so
// that a value is suggested only where the flag exists.
func declares(cmd *cli.Command, flag string) bool {
	for _, c := range cmd.Lineage() {
		for _, f := range c.Flags {
			if slices.Contains(f.Names(), flag) {
				return true
			}
		}
	}
	return false
}

// projectCandidates suggests the projects --project can name.
func (a *app) projectCandidates(*cli.Command) ([]candidate, error) {
	stateHome, err := project.StateHome(a.getenv)
	if err != nil {
		return nil, err
	}
	names, err := project.Names(stateHome)
	if err != nil {
		return nil, err
	}
	var cs []candidate
	for _, n := range names {
		cs = append(cs, candidate{value: n})
	}
	return cs, nil
}

// eventTypeCandidates suggests the event types event list --type accepts.
func eventTypeCandidates(*cli.Command) ([]candidate, error) {
	var cs []candidate
	for _, t := range event.Types() {
		cs = append(cs, candidate{value: string(t)})
	}
	return cs, nil
}

// configureCompletion adjusts the completion command that cli adds: shown in
// help, since it is how users install completion; without PowerShell, since
// siki is Unix only (§1.2); and failing like the other commands on a missing
// shell or an extra argument.
func configureCompletion(cmd *cli.Command) {
	cmd.Hidden = false
	cmd.Usage = "print the shell completion script for bash, zsh, or fish"
	cmd.Description = completionDescription
	cmd.Action = noVerb
	cmd.Commands = slices.DeleteFunc(cmd.Commands, func(c *cli.Command) bool { return c.Name == "pwsh" })
	for _, sh := range cmd.Commands {
		sh.Usage = "print the " + sh.Name + " completion script"
		sh.ArgsUsage = " "
		sh.Action = fixScript(sh.Name, sh.Action)
	}
	setUsageError(cmd)
}

const completionDescription = `Print the shell completion script for bash, zsh, or fish:

  source <(siki completion bash)                              # ~/.bashrc; needs bash-completion
  source <(siki completion zsh)                               # ~/.zshrc, after compinit
  siki completion fish > ~/.config/fish/completions/siki.fish`

// fishNameFilter is the line of cli's fish script that drops every suggestion
// starting with the program's name, such as a project or task named siki-x.
const fishNameFilter = `if not string match -q -- "siki*" $line`

// fixScript wraps the action that prints cli's script for shell: it rejects
// arguments and, for fish, keeps suggestions that start with "siki".
func fixScript(shell string, print cli.ActionFunc) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		if _, err := positional(cmd, 0, 0); err != nil {
			return err
		}
		root := cmd.Root()
		out := root.Writer
		var script bytes.Buffer
		root.Writer = &script
		err := print(ctx, cmd)
		root.Writer = out
		if err != nil {
			return err
		}
		s := script.String()
		if shell == "fish" {
			s = strings.Replace(s, fishNameFilter, "if true", 1)
		}
		_, err = io.WriteString(out, s)
		return err
	}
}
