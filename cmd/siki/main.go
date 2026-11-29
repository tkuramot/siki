// Command siki is a scheduler that runs a project's interdependent tasks as
// parallel as their dependencies and resources allow. See docs/design.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const usage = `usage: siki <project|task|resource> <command> [args]

  siki project init [--force]
  siki project apply <file> [--dry-run] [--base <seq>] [--allow-remove] [--allow-restore]
  siki project run
  siki project status
  siki project get [path] [--default <value>]
  siki project pause | resume
  siki task status <task>
  siki task get <task> [path] [--default <value>]
  siki task set <key=value>...
  siki task milestone <name>
  siki task retry <task>...
  siki resource acquire | release <name>...
  siki resource list

Every command takes --project <name>; it defaults to $SIKI_PROJECT, then the
nearest siki.yaml.
`

// errUsage reports a malformed command line; main prints the usage for it.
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
	a := &app{stdout: os.Stdout, stderr: os.Stderr, getenv: os.Getenv, cwd: cwd, now: time.Now, poll: time.Second}
	os.Exit(a.main(ctx, os.Args[1:]))
}

// app is one invocation of siki, with its environment passed explicitly.
type app struct {
	stdout, stderr io.Writer
	getenv         func(string) string
	cwd            string
	now            func() time.Time
	poll           time.Duration // how often to re-read the log while waiting
}

// main runs one command and returns the process exit code.
func (a *app) main(ctx context.Context, args []string) int {
	err := a.dispatch(ctx, args)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(a.stdout, usage)
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(a.stderr, "siki: %v\n\n%s", err, usage)
		return 2
	default:
		fmt.Fprintln(a.stderr, "siki:", err)
		return 1
	}
}

func (a *app) dispatch(ctx context.Context, args []string) error {
	if len(args) < 2 {
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			return flag.ErrHelp
		}
		return fmt.Errorf("%w: missing command", errUsage)
	}
	noun, verb, rest := args[0], args[1], args[2:]
	switch noun + " " + verb {
	case "project init":
		return a.projectInit(rest)
	case "project apply":
		return a.projectApply(ctx, rest)
	case "project run":
		return a.projectRun(ctx, rest)
	case "project status":
		return a.projectStatus(rest)
	case "project get":
		return a.projectGet(rest)
	case "project pause":
		return a.projectPause(ctx, rest)
	case "project resume":
		return a.projectResume(ctx, rest)
	case "task status":
		return a.taskStatus(rest)
	case "task get":
		return a.taskGet(rest)
	case "task set":
		return a.taskSet(ctx, rest)
	case "task milestone":
		return a.taskMilestone(ctx, rest)
	case "task retry":
		return a.taskRetry(ctx, rest)
	case "resource acquire":
		return a.resourceAcquire(ctx, rest)
	case "resource release":
		return a.resourceRelease(ctx, rest)
	case "resource list":
		return a.resourceList(rest)
	}
	return fmt.Errorf("%w: unknown command %q", errUsage, noun+" "+verb)
}
