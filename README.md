# siki

siki is a scheduler CLI that runs a project's tasks in parallel, starting each one as soon as its dependencies and resource limits allow. It was built for coding agents working through tickets side by side, but it knows nothing about agents, git, or GitHub: each task is run by a script you write (the *pipeline*), and siki decides when to start it.

- Starts tasks event by event, not in waves, and can start a task on a dependency's provisional result (e.g. an open but unmerged PR).
- Caps shared capacity, such as review load or a staging environment, with named resources.
- Keeps all state in an append-only event log, so a restart loses nothing.

siki runs on macOS and Linux only.

## Install

Requires Go 1.27.4 or later.

```sh
go install github.com/tkuramot/siki/cmd/siki@latest
siki --help                  # if not found, add $(go env GOPATH)/bin to PATH
```

## Quick start

This example runs three tickets with `sleep` standing in for the real work. `add-orders-table` runs first. `add-orders-api` starts once its PR is open (the `ready` milestone), building on the unmerged branch. `backfill-orders` waits until the table is merged (the task is done). Only one task at a time holds the `agents` resource, so the others wait for it. The whole run takes about 20 seconds.

1. Create a project in an empty directory:

   ```sh
   mkdir demo && cd demo
   siki project init            # writes siki.yaml (project name from the directory) and creates the state directory
   ```

2. Edit `siki.yaml` to declare a milestone and a resource:

   ```yaml
   name: demo
   pipeline: [./pipeline]       # command run once per task attempt, from this directory
   milestones: [ready]
   resources:
     - {name: agents, capacity: 1}
   ```

3. Write the pipeline, `./pipeline`. siki runs it with `SIKI_TASK` set to the task's ID:

   ```sh
   #!/bin/sh
   set -eu
   echo "working on $SIKI_TASK: $(siki task get . vars.title)"   # "." is this task ($SIKI_TASK)
   siki resource acquire agents         # blocks until the agents unit is free
   sleep 5                              # write the code and open a PR
   siki task set branch="siki/$SIKI_TASK"
   siki task milestone ready            # the PR is open; tasks waiting for ready start now
   siki resource release agents
   sleep 5                              # wait for review and merge
   # exit 0 → done; tasks waiting for this task to be done start now
   ```

   ```sh
   chmod +x pipeline
   ```

4. Write the plan, `plan.yaml`, and apply it:

   ```yaml
   tasks:
     - id: add-orders-table
       vars: {title: Add the orders table}
     - id: add-orders-api
       deps:
         - {task_id: add-orders-table, milestone: ready}   # starts once the table's PR is open
       vars: {title: Add the orders API}
     - id: backfill-orders
       deps: [add-orders-table]                            # waits until the table is merged
       vars: {title: Backfill orders from the legacy store}
   ```

   ```sh
   siki project apply plan.yaml --dry-run   # show the changes without applying them
   siki project apply plan.yaml
   ```

5. Start the scheduler, and watch it from another terminal in the same directory:

   ```sh
   siki project run              # stays in the foreground; Ctrl-C to stop
   ```

   ```console
   $ while sleep 1; do siki project status; done
   ...
   TASK              STATE   MILESTONES  WAITING FOR
   add-orders-table  done    ready
   add-orders-api    active  -
   backfill-orders   active  -           waits for resource agents
   ```

6. Read the results. Pipeline output goes to a log file, not the terminal; `siki task status` shows its path:

   ```sh
   siki task get add-orders-table outputs.branch   # siki/add-orders-table
   siki task get add-orders-api                    # the whole task as JSON
   siki task status add-orders-api                 # deps, milestones, resources, outputs, log path
   ```

To start over, stop `siki project run` and delete the project's state with `rm -rf "${XDG_STATE_HOME:-$HOME/.local/state}/siki/demo"`. Otherwise the finished tasks stay `done`, and a new `siki.yaml` named `demo` in another directory is refused.

## Concepts

| Term | Meaning |
|---|---|
| task | One unit of work in the plan. Its state is `pending`, `active`, `done`, or `failed` |
| pipeline | Your command that performs one task. Exit 0 means `done`; any other exit means `failed` |
| vars | String inputs to a task, set by the plan |
| outputs | String results written by the pipeline with `siki task set`; dependents read them |
| milestone | A named point the pipeline reports reaching, such as `ready` when a PR opens. Dependents can start on it before the task is done |
| resource | A named capacity declared in `siki.yaml`. The pipeline acquires and releases it |
| attempt | One run of a task's pipeline. A retry starts a new attempt |

There is no parallelism limit by default: every task whose dependencies are satisfied starts. To cap parallelism, declare a resource such as `agents: 4` and acquire it at the top of the pipeline, as in the quick start.

`limits.max_speculation_depth` in `siki.yaml` (default `1`) limits how deep tasks can stack on provisional results. With the default, a task may start on a dependency's milestone but not on a milestone of a task that itself started that way. `0` turns off starting on milestones.

## Writing a pipeline

siki runs the pipeline in the directory of `siki.yaml`. It sets three environment variables: `SIKI_PROJECT`, `SIKI_TASK`, and `SIKI_ATTEMPT_TOKEN`. Because child processes inherit them, any script or adapter the pipeline calls can run `siki` without passing `--project` or a task ID. Everything else is read through the CLI:

```sh
siki task get . vars.repo                    # "." is this task
siki task get add-orders-table outputs.ref   # a dependency's output
siki task get . | jq -r '.deps[].task_id'    # this task's dependencies
```

A pipeline writes only to its own task:

```sh
siki task set key=value ...                 # outputs; only while the task is active
siki task milestone <name>                  # must be declared in siki.yaml
siki resource acquire <name>...             # all at once or nothing; blocks
siki resource release <name>...             # all holdings are released when the task finishes
```

When a task is retried, siki rejects writes from processes of the earlier attempt, because they carry an old `SIKI_ATTEMPT_TOKEN`.

A pipeline must follow these rules, because siki depends on them to survive restarts:

- **Exit 0 only when the work is final** (e.g. the PR is merged). Exiting is the only way a task becomes `done`. If the pipeline hands work to tmux or another detached process, it must wait for the result instead of exiting.
- **Be safe to re-run.** Stopping `siki project run` kills the pipelines, and starting it again relaunches them. A relaunched pipeline must continue the work, not redo it: reuse the worktree, don't open a second PR. Outputs persist across relaunches and retries, so record progress with `siki task set`.
- **Acquire resources in the order they are declared** in `siki.yaml`. A task that holds a resource may request only resources declared after it. `acquire` rejects a request that breaks this order, which is what rules out deadlock.
- **Don't leak the variables into a shared tmux server.** If the pipeline may be the one that starts the server, start it with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux ...`.

See [§6 of the design](docs/design.md#6-pipelines) for the full contract.

## Operating a project

| To | Run |
|---|---|
| See what is running and what each task waits for | `siki project status` |
| See resource holders and waiters | `siki resource list` |
| Read the event log, or wait for an event to act on (e.g. a failure) | `siki event list [--after <seq>] [--type <type>] [--limit <n>] [--follow]` |
| Stop starting new tasks (running pipelines continue) | `siki project pause` / `siki project resume` |
| Stop a running task | `siki task status <task>` to find the pipeline's PID, then `kill <pid>`; the task becomes `failed` |
| Run a failed task again | `siki task retry <task>` |
| Change the plan | Edit `plan.yaml`, then `siki project apply plan.yaml` |

A failed task stays failed, and tasks that depend on it wait, until you retry it or change the plan. siki never retries on its own.

When applying a changed plan:

- Changes to `vars` take effect immediately. Changes to `deps` apply only to tasks that have not started yet; for a running or failed task, they take effect from its next attempt.
- Removing a task that is not `done` requires `--allow-remove`. Removing a running task is refused; stop it first.
- A removed task that had started is kept as history, with its outputs. Listing its ID again in the plan brings it back, which requires `--allow-restore`.
- A script that rewrites the plan should read `siki project get plan_seq` first and pass `--base <seq>`, so the apply is rejected if someone else changed the plan in between.

Stopping `siki project run` with Ctrl-C is safe. Running tasks stay `active`, and the next `siki project run` relaunches their pipelines.

## Project resolution and state

Every command finds its project from `--project <name>`, then `$SIKI_PROJECT`, then the nearest `siki.yaml` in the current directory or above it. A project can therefore live inside a repository or in a directory of its own for work across repositories.

State lives outside the project directory, in `$XDG_STATE_HOME/siki/<name>/` (default `~/.local/state/siki/<name>/`):

```
events.jsonl                  # the event log; the source of truth
tasks/<task>/<n>/pipeline.log # pipeline stdout and stderr, per attempt
```

If you move `siki.yaml`, run `siki project init --force` in its new directory. siki refuses to work with a `siki.yaml` other than the one registered for that name.

## Further reading

- [docs/design.md](docs/design.md): the full specification, including the [event log](docs/design.md#5-event-log), [guarantees](docs/design.md#9-guarantees), and [known limits](docs/design.md#12-open-questions-and-known-limits).
- `siki <command> --help` for each command's flags.

## Development

```sh
make build test race vet fmt
```

See [CLAUDE.md](CLAUDE.md) for code conventions.
