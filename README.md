# siki

siki is a scheduler for coding agents working through tickets in parallel. It starts each task as soon as its dependencies allow, can start a task on an unmerged PR instead of waiting for the merge, and caps each bottleneck, such as review load or a shared environment, only at the step where it matters.

siki knows nothing about agents, git, or GitHub. Each task is run by a script you or your agent write (the *pipeline*), which calls whatever tools you use: Claude Code or Codex, GitHub or GitLab, tmux or zellij. siki decides when each task starts and records what the pipeline reports. It is not a general-purpose workflow engine, and it runs on one machine, on macOS or Linux.

## Why siki

Running five agents side by side is easy. Keeping them busy without burying yourself in PRs is not.

- **Dependent tickets wait for merges.** Ticket B needs A's code, so a plain queue holds B until A is merged, which can take days of review. In siki, A's pipeline reports a *milestone* such as `ready` when its PR opens, and B starts on A's branch right away.
- **The bottleneck moves during a task.** While an agent implements, agent sessions are scarce; once the PR is open, your review time is. A single parallelism limit gets one of them wrong. In siki, the pipeline acquires a *resource* for each step and releases it after, so an `agents` resource of capacity 3 bounds implementers and an `open-prs` resource of capacity 5 bounds what waits for your review.
- **Long-running work gets interrupted.** Tasks run for hours or days, across reboots and crashes. siki keeps all state in an append-only event log, relaunches pipelines after a restart, and fences writes from stale processes.
- **Plans change while work runs.** You can revise the plan, pause, stop a task, and retry it without restarting the others.

## How it works

```
plan.yaml ──siki project apply──▶ event log ◀── siki task set / milestone, siki resource ...
                                      │                      ▲
                             siki project run ── starts ──▶ pipeline (one per attempt)
                                                             │ calls adapters
                                                             ▼
                                                    worktree / tmux / claude / gh ...
```

| Term | Meaning |
|---|---|
| task | One unit of work in the plan, usually a ticket. Its state is `pending`, `active`, `done`, or `failed` |
| pipeline | Your command that performs one task. Exit 0 means `done`; any other exit means `failed` |
| run | `siki project run`, the one process per project that starts pipelines and records what they report |
| vars | String inputs to a task, set by the plan |
| outputs | String results written by the pipeline with `siki task set`; dependents read them |
| milestone | A named point the pipeline reports reaching, such as `ready` when a PR opens. Dependents can start on it before the task is done |
| resource | A named capacity declared in `siki.yaml`. The pipeline acquires and releases it |
| attempt | One run of a task's pipeline. A retry starts a new attempt |

There is no parallelism limit by default: every task whose dependencies are satisfied starts. To cap it, declare a resource such as `agents` first in `resources`, and acquire it at the top of the pipeline.

## Install

On macOS, with [Homebrew](https://brew.sh):

```sh
brew install --cask tkuramot/tap/siki
```

Elsewhere, take a binary from the [releases](https://github.com/tkuramot/siki/releases), or build one with Go 1.27.4 or later:

```sh
go install github.com/tkuramot/siki/cmd/siki@latest
siki --version               # if not found, add $(go env GOPATH)/bin to PATH
```

Pipelines read task data as JSON, so you also need [jq](https://jqlang.org). Keep only one siki on `PATH`: pipelines run whichever they find first, and an older siki may refuse a project that a newer one has written to.

For zsh completion of commands, flags, task IDs, resources, projects, and event types, add this line to `~/.zshrc`, after `compinit`:

```sh
source <(siki completion zsh)
```

## Quick start

[`contrib/examples/quickstart`](contrib/examples/quickstart) runs three tickets in about 30 seconds, with `sleep` standing in for the agent and the review, so it needs only `siki` and `jq`. You see `add-orders-api` start as soon as `add-orders-table`'s PR is open, while `backfill-orders` waits for the merge.

The examples in `contrib/` are not installed with the binary. Use them from a clone, checked out at the release you installed, so that they match it:

```sh
git clone https://github.com/tkuramot/siki
cd siki
git checkout "$(siki --version | awk '{print $NF}')"   # your release's tag; skip for a siki built from main
cd contrib/examples/quickstart
siki project init && siki project load && siki project apply plan.yaml
siki project run                      # stays in the foreground and prints nothing
```

To see it, from another terminal in the same directory:

```sh
siki event list --follow --type task.started --type milestone.reached --type task.done
```

[Its README](contrib/examples/quickstart) explains the output, and walks you through stopping and restarting run, and failing and retrying a task.

## Your own project

A project is three files in a directory of your choice, inside a repository or beside the repositories it works on:

```yaml
# siki.yaml
name: checkout-v2
pipeline: [./pipeline]              # run once per attempt, from this directory, without a shell
milestones: [ready]
resources:
  - {name: agents, capacity: 3}
```

```yaml
# plan.yaml
tasks:
  - id: add-orders-table
    vars: {ticket: "12"}
  - id: add-orders-api
    deps: [{task_id: add-orders-table, milestone: ready}]
    vars: {ticket: "13"}
```

```sh
#!/bin/sh
# pipeline
set -eu
ticket=$(siki task show . --json | jq -er .vars.ticket)     # "." is this task
siki resource acquire agents
# ...an agent implements $ticket in a worktree; wait until it is done
siki resource release agents
branch="siki/$SIKI_TASK"
# ...push $branch and open the PR
siki task set ref="$branch"                                 # dependents build on it
siki task milestone ready                                   # add-orders-api starts now
# ...wait until the PR is merged, then exit 0: the task is done
```

Then, in that directory:

```sh
chmod +x pipeline
siki project init                   # registers the project named in siki.yaml; writes a template if there is none
siki project load                   # puts the milestones and resources of siki.yaml in effect
siki project apply plan.yaml
siki project run
```

This sketch redoes its work when run restarts; a real pipeline must not (see [Reviewing a pipeline](#reviewing-a-pipeline)), so it is longer. You rarely write it from scratch:

- **Ask your agent.** The `siki` Claude Code plugin has skills that write and review a pipeline for your repository and tools (`workflow`), turn tickets into a plan (`plan`), and diagnose a stuck project (`troubleshoot`). The `workflow` skill also writes adapters for tools the examples don't cover, such as GitLab, Codex, or zellij:

  ```
  /plugin marketplace add tkuramot/siki
  /plugin install siki@siki
  ```

  The plugin follows the main branch, and its `workflow` skill checks your siki's commands before using them. To pin it to your release instead, add the marketplace as `tkuramot/siki#v<version>`.

- **Adapt an example.** [`contrib/examples/claude-tmux-github`](contrib/examples/claude-tmux-github) runs one GitHub issue per task: Claude Code implements it in a tmux window, an independent Claude reviews the diff, you review the draft PR, and teammates review it after you; the pipeline merges it once a teammate approves. Its adapters in [`contrib/adapters`](contrib/adapters) wrap git worktrees, tmux, Claude Code, and `gh`.

### Writing a pipeline

run starts the pipeline in the directory of `siki.yaml` with `SIKI_PROJECT`, `SIKI_TASK`, and `SIKI_ATTEMPT_TOKEN` set. Child processes inherit them, so any script or agent the pipeline starts can call `siki` without passing a project or task ID. A pipeline reads anything through the CLI, and writes only to its own task:

```sh
siki task show . --json | jq -er .vars.repo                    # "." is this task
siki task show add-orders-table --json | jq -er .outputs.ref   # a dependency's output
siki task set key=value ...                  # outputs; only while the task is active
siki task milestone <name>                   # must be declared in siki.yaml and loaded
siki resource acquire <name>...              # all at once or nothing; blocks
siki resource release <name>...              # all holdings are released when the task finishes
```

When a task is retried, siki rejects writes from processes of the earlier attempt, because they carry an old `SIKI_ATTEMPT_TOKEN`. See [§6 of the design](docs/design.md#6-pipelines) for the full contract.

### Reviewing a pipeline

Whoever writes the pipeline, check these rules, because siki depends on them to survive restarts:

- **Exit 0 only when the work is final** (e.g. the PR is merged). Exiting is the only way a task becomes `done`. If the pipeline hands work to tmux or another detached process, it must wait for the result instead of exiting.
- **Be safe to re-run.** Stopping `siki project run` kills the pipelines, and starting it again relaunches them. A relaunched pipeline must continue the work, not redo it: reuse the worktree, don't open a second PR. Outputs persist across relaunches and retries, so record progress with `siki task set`.
- **Acquire resources in the order they are declared** in `siki.yaml`: while holding resources, a task may acquire only resources declared after them. `acquire` rejects a request that breaks this.
- **Don't leak the variables into a shared tmux server.** If the pipeline may be the one that starts the server, start it with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux ...`.

## Milestones: start on unmerged work

A milestone is a name declared in `siki.yaml` that the pipeline reports with `siki task milestone`, such as `ready` when the PR opens. A dependency waits either for the task to be `done` or for one of its milestones:

```yaml
tasks:
  - id: add-orders-api
    deps:
      - {task_id: add-orders-table, milestone: ready}   # build on the open PR
  - id: backfill-orders
    deps: [add-orders-table]                            # wait for the merge
```

A dependent that starts on a milestone reads the dependency's outputs, such as its branch, and builds on them; choosing the base is the pipeline's job. If review changes the dependency later, the dependent may need to follow it, so stacking is bounded: `limits.speculation_depth` (default `1`) lets a task start on a dependency's milestone, but not on a milestone of a task that itself started that way. `0` turns off starting on milestones.

## Resources: cap each bottleneck where it bites

A resource is a named capacity declared in `siki.yaml`, such as `open-prs` awaiting your review, concurrent `agents`, a shared dev server, or a rate-limited API. The pipeline acquires it right before the step that needs it and releases it right after, so a task waiting days for review does not hold an `agents` unit. A resource bounds how many tasks hold it at once; it does not express rates over time.

```yaml
resources:                     # long-held first: a task may acquire only resources declared after those it holds
  - {name: open-prs, capacity: 5}
  - {name: local-env, capacity: 1}
```

```sh
siki resource acquire open-prs   # blocks until a unit is free
gh pr create --draft ...
siki resource acquire local-env  # borrow the dev server while holding open-prs
./scripts/e2e
siki resource release local-env
```

Unlike a semaphore improvised in shell:

- an `acquire` of several resources is granted all at once or not at all;
- deadlock cannot happen, because `acquire` rejects a request that breaks the declaration order;
- holdings belong to the task, not the process, so they survive a relaunch of the pipeline, and are released when the task finishes.

A resource counts units; it does not name them. For three interchangeable dev environments, declare `capacity: 3`; picking a free one, for example with a lock file per environment, is the job of the pipeline or an adapter. If each task can instead get its own environment, such as a port derived from its ID, the capacity just bounds how many run at once.

## Operating a project

| To | Run |
|---|---|
| See what is running and what each task waits for | `siki project show` |
| See resource holders and waiters | `siki resource list` |
| Watch what run starts and grants, read the event log, or wait for an event to act on (e.g. a failure) | `siki event list [--after-seq <seq>] [--type <type>] [--match <regexp>] [--limit <n>] [--follow] [--json]` |
| Stop starting new tasks (running pipelines continue) | `siki project pause` / `siki project resume` |
| Stop a running task | `siki task show <task>` to find the pipeline's PID, then `kill <pid>`; the task becomes `failed` |
| Run a failed task again | `siki task retry <task>` |
| Change the plan | Edit `plan.yaml`, review the changes with `siki project apply plan.yaml --dry-run`, then apply it without `--dry-run` |
| Change milestones, resources, or limits | Edit `siki.yaml`, then `siki project load`. Until then they are not in effect, and `siki project show` warns. run picks up a load without a restart |

A failed task stays failed, and tasks that depend on it wait, until you retry it or change the plan. siki never retries on its own.

When applying a changed plan:

- Changes to `vars` take effect immediately. Changes to `deps` apply only to tasks that have not started yet; for a running or failed task, they take effect from its next attempt.
- Removing a task that is not `done` requires `--allow-remove`. Removing a running task is refused; stop it first.
- A removed task that had started is kept as history, with its outputs. Listing its ID again in the plan brings it back, which requires `--allow-restore`.
- A script that rewrites the plan should read `plan_seq` from `siki project show --json` first and pass `--base-seq <seq>`, so the apply is rejected if someone else changed the plan in between.

Stopping `siki project run` with Ctrl-C is safe. Running tasks stay `active`, and the next `siki project run` relaunches their pipelines.

## Project resolution and state

Every command finds its project from `--project <name>`, then `$SIKI_PROJECT`, then the nearest `siki.yaml` in the current directory or above it. A project can therefore live inside a repository or in a directory of its own for work across repositories.

State lives outside the project directory, in `$XDG_STATE_HOME/siki/<name>/` (default `~/.local/state/siki/<name>/`):

```
events.jsonl                  # the event log; the source of truth
tasks/<task>/<n>/pipeline.log # pipeline stdout and stderr, per attempt
```

If you move `siki.yaml`, run `siki project init --force` in its new directory. siki refuses to work with a `siki.yaml` other than the one registered for that name.

## Stability

siki is at 0.x. `siki.yaml`, the `--json` output, and the event log follow the [compatibility rules](docs/design.md#111-compatibility-rules) of the design; a 0.x release that must break one bumps the minor version and says so in [CHANGELOG.md](CHANGELOG.md), with how to migrate. An older siki refuses an event log it cannot read rather than misread it.

## Further reading

- [docs/design.md](docs/design.md): the full specification, including [resources](docs/design.md#44-resources), the [event log](docs/design.md#5-event-log), [guarantees](docs/design.md#9-guarantees), and [known limits](docs/design.md#12-open-questions-and-known-limits).
- `siki <command> --help` for each command's flags.

## Development

```sh
make build test race vet fmt
```

See [CLAUDE.md](CLAUDE.md) for code conventions.
