// Command siki is a scheduler that runs tasks in parallel within their
// dependencies and resource limits. See docs/design.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
)

// version is set at release build time with -ldflags "-X main.version=...".
// It is the one package-level variable, since -X can set nothing else.
var version string

// errUsage reports a malformed command line; main exits 2 for it.
var errUsage = errors.New("invalid arguments")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "siki:", err)
		os.Exit(1)
	}
	// run and a waiting acquire re-read the log every second (§12).
	a := &app{stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv, cwd: cwd, now: time.Now, poll: time.Second, version: buildVersion()}
	os.Exit(a.main(ctx, os.Args[1:]))
}

// app is one invocation of siki, with its environment passed explicitly.
type app struct {
	stdout, stderr io.Writer
	getenv         func(string) string
	cwd            string
	now            func() time.Time
	poll           time.Duration // how often to re-read the log while waiting
	version        string
}

// buildVersion is the version siki was released as, else the version Go
// recorded at build time (the module's for go install, a pseudo-version from
// git for a build in a clone), else "devel".
func buildVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "devel"
}

// main runs one command and returns the process exit code.
func (a *app) main(ctx context.Context, args []string) int {
	err := a.dispatch(ctx, args)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintln(a.stderr, "siki:", err)
		return 2
	case errors.Is(err, event.ErrNewerFormat):
		fmt.Fprintln(a.stderr, "siki:", err)
		// A pipeline may find an older siki on PATH than the one run is.
		fmt.Fprintf(a.stderr, "siki: this is siki %s; every siki on PATH, pipelines' included, must be at least as new as the last one that wrote the log (see 'which -a siki')\n", a.version)
		return 1
	default:
		fmt.Fprintln(a.stderr, "siki:", err)
		return 1
	}
}

func (a *app) dispatch(ctx context.Context, args []string) error {
	return a.command().Run(ctx, append([]string{"siki"}, args...))
}

// command builds the command tree of §7: nouns, each with its verbs (D16).
func (a *app) command() *cli.Command {
	root := &cli.Command{
		Name:    "siki",
		Version: a.version,
		Usage:   "schedule tasks in parallel within their dependencies and resource limits",
		Description: "Every command takes --project <name>; it defaults to $SIKI_PROJECT,\n" +
			"then the nearest siki.yaml.",
		Flags:           []cli.Flag{&cli.StringFlag{Name: "project", Usage: "project `name`"}},
		HideHelpCommand: true,
		// completion sits beside the nouns, like --help: it acts on no target (D16).
		EnableShellCompletion:           true,
		ConfigureShellCompletionCommand: configureCompletion,
		Writer:                          a.stdout,
		ErrWriter:                       a.stderr,
		// main reports errors and picks the exit code; cli must not exit.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Action:         noVerb,
		Commands: []*cli.Command{
			{
				Name:   "project",
				Usage:  "act on the project",
				Action: noVerb,
				Commands: []*cli.Command{
					{
						Name:      "init",
						Usage:     "write a template siki.yaml here and create the state directory",
						ArgsUsage: " ",
						Flags:     []cli.Flag{&cli.BoolFlag{Name: "force", Usage: "re-point the state directory at this siki.yaml"}},
						Action:    a.projectInit,
					},
					{
						Name:      "load",
						Usage:     "make the milestones, resources, and limits of siki.yaml those in effect",
						ArgsUsage: " ",
						Action:    a.projectLoad,
					},
					{
						Name:      "apply",
						Usage:     "set the plan",
						ArgsUsage: "<file>",
						Flags: []cli.Flag{
							&cli.BoolFlag{Name: "dry-run", Usage: "print the diff without applying it"},
							&cli.Int64Flag{Name: "base-seq", Usage: "reject unless plan_seq is still `seq`"},
							&cli.BoolFlag{Name: "allow-remove", Usage: "allow dropping tasks that are not done"},
							&cli.BoolFlag{Name: "allow-restore", Usage: "allow bringing history tasks back"},
							jsonFlag(),
						},
						Action: a.projectApply,
					},
					{Name: "run", Usage: "run the runloop in the foreground", ArgsUsage: " ", Action: a.projectRun},
					{
						Name:      "show",
						Usage:     "show one line per task, or the project as JSON",
						ArgsUsage: " ",
						Flags:     []cli.Flag{jsonFlag()},
						Action:    a.projectShow,
					},
					{Name: "pause", Usage: "stop starting tasks", ArgsUsage: " ", Action: a.projectPause},
					{Name: "resume", Usage: "resume starting tasks", ArgsUsage: " ", Action: a.projectResume},
				},
			},
			{
				Name:   "task",
				Usage:  "act on one task",
				Action: noVerb,
				Commands: []*cli.Command{
					{
						Name:          "show",
						Usage:         "show one task in detail, or as JSON; . is $SIKI_TASK",
						ArgsUsage:     "<task>",
						Flags:         []cli.Flag{jsonFlag()},
						Action:        a.taskShow,
						ShellComplete: a.completeArgs(1, a.taskCandidates(func(*core.Task) bool { return true })),
					},
					{Name: "set", Usage: "write its own task's outputs", ArgsUsage: "<key=value>...", Action: a.taskSet},
					{Name: "milestone", Usage: "record that its own task reached a milestone", ArgsUsage: "<name>", Action: a.taskMilestone},
					{
						Name:          "retry",
						Usage:         "return failed tasks to pending",
						ArgsUsage:     "<task>...",
						Action:        a.taskRetry,
						ShellComplete: a.completeArgs(-1, a.taskCandidates(retryable)),
					},
				},
			},
			{
				Name:   "resource",
				Usage:  "act on resources",
				Action: noVerb,
				Commands: []*cli.Command{
					{
						Name:          "acquire",
						Usage:         "acquire resources for its own task, all at once",
						ArgsUsage:     "<name>...",
						Action:        a.resourceAcquire,
						ShellComplete: a.completeArgs(-1, a.resourceCandidates),
					},
					{
						Name:          "release",
						Usage:         "release resources of its own task",
						ArgsUsage:     "<name>...",
						Action:        a.resourceRelease,
						ShellComplete: a.completeArgs(-1, a.resourceCandidates),
					},
					{
						Name:      "list",
						Usage:     "show each resource's holders and waiters",
						ArgsUsage: " ",
						Flags:     []cli.Flag{jsonFlag()},
						Action:    a.resourceList,
					},
				},
			},
			{
				Name:   "event",
				Usage:  "read the event log",
				Action: noVerb,
				Commands: []*cli.Command{
					{
						Name:      "list",
						Usage:     "print events, one per line",
						ArgsUsage: " ",
						Flags: []cli.Flag{
							&cli.Int64Flag{Name: "after-seq", Usage: "print only events after `seq`"},
							&cli.StringSliceFlag{Name: "type", Usage: "print only events of `type`; repeat for several"},
							&cli.StringSliceFlag{Name: "match", Usage: "print only events whose committed line matches `regexp`; repeat to require all"},
							&cli.IntFlag{Name: "limit", Usage: "exit after printing `n` events"},
							&cli.BoolFlag{Name: "follow", Usage: "keep printing events as they are appended"},
							jsonFlag(),
						},
						Action: a.eventList,
						// A --match regexp may hold commas, so repeating a flag is the only list.
						DisableSliceFlagSeparator: true,
					},
				},
			},
		},
	}
	setUsageError(root)
	a.completeFlagValues(root)
	return root
}

// jsonFlag selects the output that is a public contract; without it a
// command prints for people, in a format that may change (§7, D14).
func jsonFlag() cli.Flag {
	return &cli.BoolFlag{Name: "json", Usage: "print JSON, the stable contract"}
}

// noVerb is the action of the root and of each noun: reaching it means the
// verb is missing or unknown.
func noVerb(_ context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return usageError(cmd, "unknown command %q", cmd.Args().First())
	}
	return usageError(cmd, "missing command")
}

// setUsageError makes every command return flag errors as usage errors
// instead of printing its help, which would pollute a captured stdout.
func setUsageError(cmd *cli.Command) {
	cmd.OnUsageError = func(_ context.Context, cmd *cli.Command, err error, _ bool) error {
		return usageError(cmd, "%v", err)
	}
	for _, sub := range cmd.Commands {
		setUsageError(sub)
	}
}

func usageError(cmd *cli.Command, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s (see '%s --help')", errUsage, cmd.FullName(), fmt.Sprintf(format, args...), cmd.FullName())
}
