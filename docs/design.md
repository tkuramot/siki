# siki Design

This document specifies siki v1: the smallest version that meets the goals of §1.1. Releases implementing it are numbered 0.x (§11.1). §1–§9 say what siki does; §10 says why. Features deliberately left out, and how to add them without breaking v1 users, are in §11.

## 1. Overview

siki is a scheduler CLI that runs a project's interdependent tasks as parallel as possible while respecting their dependencies and resource limits. Its main use case is coding agents working through tickets in parallel, but the core knows nothing about agents, git, or GitHub.

```
plan.yaml ──siki project apply──▶ event log ◀── siki task set / milestone, siki resource ...
                                      │                      ▲
                             siki project run ── starts ──▶ pipeline (one per attempt)
                                                             │ calls adapters
                                                             ▼
                                                    worktree / tmux / claude / gh ...
```

The core handles four things: **tasks, dependencies, resources, and events**. All concrete work is done by external commands: a *pipeline* runs one task's steps, and *adapters* are the tools it calls.

### 1.1 Goals

- Start each task the moment its constraints allow, instead of in waves.
- Let a task start on a dependency's provisional output before it is final (e.g. build on an unmerged PR).
- Bound review load and other shared capacities with named resources.
- Let the human intervene: pause the project, stop a task, retry it, revise the plan.
- Survive restarts with no loss of state.

### 1.2 Non-goals

- A general-purpose workflow engine.
- Distributed execution. One machine; projects are independent of each other.
- Implementing agents, review, or VCS operations. Reference adapters live in `contrib/`; skills that help an agent write pipelines, plan, and troubleshoot live in the `siki` Claude Code plugin (§13).
- A web UI.
- Windows. siki targets Unix (macOS, Linux).
- Protection from the pipelines it runs. They run as the same user and can append to the event log directly. The attempt token (§6.1) prevents mistakes, not misuse.
- Stopping processes other than the pipeline itself: its descendants, or leftovers of an earlier attempt. siki rejects their writes; their side effects are covered by the pipeline's idempotency (§6.1, D18, D20).

### 1.3 Design principles

1. **The core interprets no domain.** It reasons about tasks, dependencies, resources, and events. Everything domain-specific — what a task does, what a var, output, or milestone means — is opaque data or an external command. (D1, D4, D10)
2. **One log, one decider.** Every fact is appended to a single event log, and the board is a replay of it. Anyone may record facts; only `siki project run` records decisions. (D6, D7)
3. **Start as soon as allowed; express capacity as resources.** A task starts the moment its dependencies permit. Every capacity limit — review load, a shared environment, parallelism — is a resource rather than a special case. (D2, D5)
4. **Assume interruption.** Every step must be safe to re-run, because restarts and crashes are normal operation. (D8)
5. **Keep in the core only what glue cannot do reliably.** Pipelines and adapters are glue that a coding agent writes per project. The core holds what such glue tends to get wrong or cannot decide alone: serialized appends, all-or-nothing grants, crash recovery, and decisions that need the whole project's state. (D17)

## 2. Concepts

| Term | Meaning |
|---|---|
| project | A `siki.yaml` plus its event log. The unit of configuration, the board, and `siki project run` |
| board | Everything the event log says about a project now: its tasks (history included) with their states, holdings, and waiting requests, the milestones, resources, and limits in effect, whether it is paused, the seq of the last plan, and the seq of the last event. A replay of the log; never stored |
| task | The unit of work. Has an ID, dependencies, vars, outputs, reached milestones, and the resources it currently holds |
| state | Where a task is in its lifecycle: `pending`, `active`, `done`, or `failed`. Decided by the core |
| finished | A task that is `done` or `failed` |
| vars | String key-values given by the plan. Inputs to the pipeline |
| outputs | String key-values reported by the pipeline. Results that dependents can read |
| milestone | A named point the pipeline reports reaching (e.g. `ready` when a PR is open). Declared in `siki.yaml` and loaded (D22); cleared on retry |
| speculative start | Starting a task on a dependency that has reached a milestone but is not yet `done` |
| resource | A named capacity, acquired and released by pipelines. Used for review load, shared environments, and parallelism |
| pipeline | External command that performs one task. Started by run as its child process |
| run | Short for `siki project run`: the one process per project that starts pipelines and records decisions |
| attempt | One run of a task's pipeline, numbered from 1. A retry starts a new attempt; relaunching after run restarted continues the same one |
| attempt token | A random value per attempt, passed to the pipeline as `SIKI_ATTEMPT_TOKEN`. Writes for a task are accepted only with the current attempt's token (§6.1) |
| history | Tasks that have started at least once and were dropped from the plan. Kept with their state and outputs (§4.6) |
| adapter | A concrete tool called by pipelines (worktree, tmux, claude, gh, ...) |

## 3. Usage at a glance

```sh
# human: set up and start
cd ~/work/checkout-v2 && siki project init     # writes siki.yaml, creates the state directory
$EDITOR siki.yaml                              # declare milestones and resources
siki project load                              # make them those in effect
./planner tickets/ > plan.yaml                 # or write it by hand
siki project apply plan.yaml --dry-run         # review the diff
siki project apply plan.yaml
siki project run                               # foreground; e.g. in its own tmux window
siki project show                              # what is running, waiting, and why

# pipeline: started by siki project run with SIKI_PROJECT, SIKI_TASK, and SIKI_ATTEMPT_TOKEN set
repo=$(siki task show . --json | jq -er .vars.repo)
siki task set status=implementing
...
siki resource acquire open-prs                 # blocks until an open-prs unit is free
siki task set ref="$branch"
siki task milestone ready                      # dependents waiting for ready may now start
# ...poll until merged
./replan                                       # re-examine the plan (possibly asking the human) before dependents waiting for done start
exit 0                                         # → done; dependents waiting for done start now

# human: stop a task, then retry or drop it
siki project pause
siki task show orders-page                     # shows the pipeline's PID
kill <pid>                                     # → failed
siki task retry orders-page                    # or remove it from plan.yaml and apply
siki project resume
```

## 4. Data model

### 4.1 Plan

```yaml
# plan.yaml
tasks:
  - id: add-users-table              # [a-z0-9][a-z0-9-]*, unique
    title: Add the users table       # optional, display only
    vars: {repo: backend, ticket: tickets/12.md}
  - id: add-orders-table
    deps: [add-users-table]          # a bare ID waits for done
    vars: {repo: backend, ticket: tickets/13.md}
  - id: orders-page
    deps:
      - {task_id: add-orders-table, milestone: ready}
    vars: {repo: frontend, ticket: tickets/14.md}
  - id: fix-login
    priority: high                   # normal (default) or high (§4.4)
    vars: {repo: backend, ticket: tickets/15.md}
```

- Keys of `vars` and `outputs` match `[a-z0-9_][a-z0-9_-]*`; values are strings. Structured data goes in a file whose path is stored as a value.
- No name or key starts with `-`, so that the CLI never reads one as a flag (§7).
- YAML is a superset of JSON, so a planner may write the plan as JSON: `{"tasks": [{"id": "a", "deps": ["b"]}]}`.
- The plan does not mention resources. To keep two tasks from running at the same time, make one depend on the other (D5).
- Plan order means nothing to scheduling: tasks start when their dependencies allow and are granted resources in the order they ask (§4.4). It is kept for display, as of the last plan applied: a plan that only moves tasks is not a change (§4.6), so it appends nothing and the board keeps the old order.
- `priority` is `normal` or `high`. It affects only resource grants: a `high` task's requests go first and may use reserved units (§4.4). It does not affect starts, which are not limited (D23).

### 4.2 States

```
pending ──▶ active ──┬──▶ done
   ▲                 └──▶ failed
   └──── retry ─────────────┘
```

| State | Meaning |
|---|---|
| `pending` | Waiting for dependencies or an unpaused project |
| `active` | The pipeline is running, possibly blocked on a resource, or waits to be relaunched after run restarted (§6.2) |
| `done` | The pipeline exited 0. Final |
| `failed` | The pipeline exited non-zero, was killed, or could not be started. Dependents wait until the human retries it or changes the plan |

The core alone decides states, from pipeline starts and exits and from human commands. What the pipeline reports about its progress is a milestone (§4.3) or an output, never a state. Domain stages such as "reviewing" are outputs (e.g. `status=reviewing`).

`siki task retry <task>...` moves `failed` tasks in the plan back to `pending`; to retry a history task, add it back to the plan first. Retrying is always the human's decision. The new attempt gets a new token and starts as soon as its dependencies allow; processes of the previous attempt may still be running, but their writes are rejected (§6.1).

To stop a running task, the human kills its pipeline (`siki task show` shows the PID); the task becomes `failed`. Pausing the project first keeps run from starting other work meanwhile.

### 4.3 Dependencies, milestones, and speculative start

A milestone is a name declared in `siki.yaml` (`milestones: [ready, merged]`) and reported by the pipeline with `siki task milestone <name>`. The core gives names no meaning; a project might use `ready` for "PR open" and `merged` for "merged, awaiting a production check".

| Dependency | Satisfied when |
|---|---|
| `<task>` (default) | The dependency is `done` |
| `{task_id: <task>, milestone: <name>}` | The dependency is `active` and has reached the milestone in its current attempt, or is `done` |

- Milestone names match `[a-z0-9][a-z0-9-]*` and must be declared; `apply` rejects a dependency on an undeclared milestone. "Declared" means in effect: an edit to `siki.yaml` takes effect with `siki project load` (D22). `load` rejects dropping a milestone that a dependency of a task in the plan names, even one that can no longer take effect; apply a plan without it first.
- A pipeline reaches milestones while `active`, in any order. Reaching one already reached does nothing, even if it is no longer declared, so a relaunched pipeline can repeat the step. Otherwise `siki task milestone` exits non-zero for an undeclared name or a task that is not `active`.
- Milestones belong to the attempt. A relaunched pipeline keeps them; a retry clears them, so dependents that have not started wait for the new attempt. Outputs, in contrast, persist across retries (§4.5).

A task that starts on a milestone of a dependency that is not yet `done` starts *speculatively*: its work rests on a provisional result that may still change (e.g. after review), forcing rework.

`limits.speculation_depth` bounds how far speculation can chain. The depth of a dependency edge is the length of the longest chain of not-yet-`done` tasks that starts at the dependency and follows milestone edges, the dependency itself included. When a milestone edge's depth exceeds the limit, the core treats that edge as waiting for `done`. The default is 1: a task may start on a provisional result, but not on one that itself rests on another. `0` disables speculative start.

The core does not pick a starting point (git base) for the task; the pipeline reads its dependencies' outputs and decides. A provisional result changes by its pipeline updating its outputs (e.g. a new `ref` after review fixes); the milestone stays reached, and following the change is the dependent pipeline's job. If a dependency fails after reaching a milestone, dependents that already started keep running (§12).

### 4.4 Resources

```yaml
# siki.yaml
resources:                  # a list: the order matters (below)
  - {name: open-prs, capacity: 6, reserved: 1}   # 5 for any task, 1 more for high-priority ones
  - {name: staging, capacity: 1}
  - {name: test-db, capacity: 1}
```

A resource has a name, a capacity, and a number of reserved units (`0` unless given, below `capacity`). Every resource must be declared; acquiring or releasing an undeclared name that the task does not hold is an error (D5). As with milestones, "declared" means in effect: an edit to `siki.yaml` takes effect with `siki project load` (D22). The pipeline acquires and releases resources mid-run, only while its task is `active`:

```sh
siki resource acquire open-prs            # blocks until granted
siki resource acquire staging test-db     # all at once, or nothing
siki resource release staging test-db
```

- **All or nothing.** `acquire` takes one unit of each named resource. It blocks until all of them can be granted together and never grants part of the request.
- **Declaration order.** A task may acquire again while holding resources, but every resource it newly requests must come after every resource it holds in the `resources` list. A task may also have only one request waiting at a time. `acquire` rejects a request that breaks either rule. Together they make a cycle of waits, and so deadlock, impossible (D5). Declare long-held resources first: holding `open-prs` while briefly borrowing `staging` needs `open-prs` declared before `staging`.
- **Holdings belong to the task**, not the process, so they survive a relaunch. `acquire` of an already held resource returns at once for that resource and is exempt from the order check; `release` of a declared resource not held does nothing. A relaunched pipeline can therefore pass its acquire and release steps again. A resource that `load` drops while it is held stays held until released or the task finishes, and `acquire` and `release` accept it as for a declared one. It takes no part in the order check, since no task can wait for it, and it appears only in the task's `resources`, not among the project's (§6.3).
- **Changed declarations.** `load` may change `resources` while tasks hold and wait. It rejects dropping a resource that a waiting request names, since the request could never be granted. It also rejects a new order that a waiting request breaks, checked as `acquire` would check the request now. So every waiting request obeys the order in effect, and a cycle of waits stays impossible. A capacity lowered below the current holders, or reserved units raised above the free ones, grants nothing until enough are released.
- All holdings are released when the task finishes. A retried attempt starts with none.
- **Reserved units.** A request from a task of `normal` priority is granted only while the resource's holders number fewer than `capacity` minus `reserved`; one from a `high` task, while they number fewer than `capacity`. Holders of either priority count toward both. So `capacity` stays the bound on holders, and reserved units stay free for a `high` task even when no such task waits (D23). Lowering a task's priority leaves its holdings as they are.
- **Grant order.** Waiting requests from `high` tasks are granted first, then those from `normal` tasks; within a priority, in the order they were made. A task's priority is read from the plan in effect, so applying a new priority reorders a request that is already waiting. Plan order plays no part: what must run first is a dependency, and reordering a plan changes nothing. A request that cannot be granted yet does not block later requests that can, so a request for several resources may wait long (§12). Grants require run; while it is down, `acquire` keeps waiting.
- **Parallelism** is unlimited by default: every task whose dependencies are satisfied starts. To bound it, declare a resource such as `{name: agents, capacity: 4}` first in `resources`, acquire it first thing in the pipeline, and release it once the agent's work is done, so that a task waiting days for review does not hold a unit.
- A task starts on the state of its dependencies at start time. If it then waits long for a resource, a dependency may have failed meanwhile; a pipeline that cares re-reads its dependencies after `acquire` returns.

A waiting request belongs to the pipeline that made it. A blocked `acquire` whose request is dropped exits non-zero. Requests are dropped:

1. when `siki resource acquire` is interrupted (`resource.withdrawn`, recorded by the command);
2. when the task is relaunched (`task.relaunched`), since the request belongs to the pipeline that was killed or orphaned;
3. when the task finishes.

On start, run records all relaunches before any grant, so a dropped request is never granted (§6.2).

### 4.5 Who writes vars and outputs

| Field | Written by | When |
|---|---|---|
| `vars` | `siki project apply` only | In any state |
| `outputs` | `siki task set`, with the current attempt token | While `active` |

The plan file has no place for outputs, so a planner regenerating the plan from stale state cannot overwrite them (D12). Outputs persist across retries, so an idempotent pipeline can pick up where it left off. `siki task set key=` stores an empty string; keys cannot be removed.

To retry from scratch instead, the human changes a var the pipeline keys on (e.g. bumps `vars.restart`); the pipeline records the value it ran with as an output and ignores the other outputs when that recorded value differs.

### 4.6 Applying a plan

`siki project apply <file>` makes the file the desired plan. It works on tasks in every state (D9):

| Change | `pending` | `active` | `failed` | `done` |
|---|---|---|---|---|
| `title`, `vars` | Immediate | Immediate (re-reading is the pipeline's business) | Immediate | Immediate |
| `priority` | Immediate | Immediate: applies to its waiting request and later ones | Immediate | Immediate |
| `deps` | Immediate | Recorded; effective from the next attempt | Recorded; effective on retry | Recorded; never takes effect |
| Task missing from file | Deleted if it never started (`attempt` 0); otherwise kept as history. Needs `--allow-remove` | Error (stop it first, §4.2) | Kept as history. Needs `--allow-remove` | Kept as history |

- A task that has started is never deleted, so its outputs survive whatever the plan does.
- A dependency may name a `done` task kept as history, so a planner can leave finished tasks out of the next plan. A dependency on a history task that is not `done` is rejected, since nothing could satisfy it; add the task back and retry it, or drop the dependency.
- Listing a history task's ID again brings it back with its state and outputs. Since a planner reusing an old ID for new work would get a task that is already `done`, this needs `--allow-restore`.
- Apply also rejects cycles, dependencies on IDs that are neither in the plan nor `done` in history, undeclared milestones, duplicate IDs, and malformed keys.
- A plan with no changes appends nothing.

**Concurrent applies.** Several pipelines may replan at once, and a planner that reads the plan and then applies a revision would silently undo an apply made in between. `apply --base-seq <seq>` is rejected if the plan has changed since that `plan_seq` (§6.3); the planner re-reads and tries again. Planners always pass `--base-seq`.

**Output.** `--dry-run` prints the diff without applying it. With `--json`:

```json
{"base_seq": 12, "plan_seq": 40,
 "changes": [{"task_id": "orders-page", "kind": "modify", "fields": ["vars"]}]}
```

| Key | Meaning |
|---|---|
| `base_seq` | The `plan_seq` the diff was taken against |
| `plan_seq` | The plan's `plan_seq` after the apply; equals `base_seq` if nothing changed. Absent with `--dry-run` |
| `kind` | `add`, `modify`, `restore`, or `remove` (dropped from the plan; kept as history if it ever started) |
| `fields` | For `modify` and `restore`: which of `title`, `deps`, `vars`, `priority` differ. Moving a task within the plan is not a change |

A replan script shows the dry run's diff to the human and applies with `--base-seq` set to its `base_seq`, so what is applied is exactly what was approved; the resulting `plan_seq` is the `--base-seq` of the next revision.

## 5. Event log

### 5.1 Format

One JSON object per line in `events.jsonl`. Envelope fields are fixed; the payload lives in `data` (D6).

```json
{"seq":42,"format":1,"time":"2026-11-29T16:40:00+09:00","type":"milestone.reached","task_id":"add-orders-table","attempt":1,"data":{"milestone":"ready"}}
```

`format` is the log format of the siki that appended the event. It goes up when an older siki, skipping event types and fields it does not know (§11.1), would replay the log into a different board.

- A siki refuses to replay or append to a log holding an event of a format newer than its own, since a wrong board would lead to wrong decisions and to writes validated against it. It says to upgrade and names its own version: often the older siki is a second install that a pipeline finds first on `PATH`.
- `siki event list` still prints such a log, since it only passes lines on.
- Every event carries the format, so the refusal needs no header and holds as soon as a newer siki appends. The cost is that from then on an older siki cannot be used on that project.

`task_id` and `attempt` are present on task events. `attempt` is the attempt the event belongs to: the one `task.started` starts, the one a pipeline wrote for, the one that finished or is retried. A reader acting on one event, such as a notifier of `task.failed`, can name the attempt and its `tasks/<task>/<n>/pipeline.log` without replaying the log, even after a retry has moved the task on.

### 5.2 Write rules

- Appends are serialized with a file lock; `seq` is assigned under the lock.
- Commands that validate (`project apply`, `task set`, `task retry`, ...) validate against the board while holding the lock, then append. For writes with an attempt token, validation includes the token check (§6.1), so a retry cannot slip in between the check and the append.
- Decision events are appended only by run.

Because appends are ordered, outputs set before `siki task milestone` are readable by every dependent that starts on that milestone. Decisions may depend on things outside the log, such as an exit code, but the decisions themselves are recorded, so replay reproduces the board without them.

### 5.3 Events

| type | Kind | Appended by | data |
|---|---|---|---|
| `plan.applied` | fact | `siki project apply` | `plan` |
| `milestone.declared` | fact | `siki project load`, when the `milestones` of `siki.yaml` differ from those in effect (D22) | `milestones` |
| `resource.declared` | fact | `siki project load`, when the `resources` of `siki.yaml` differ from those in effect (D22) | `resources` |
| `limits.set` | fact | `siki project load`, when the `limits` of `siki.yaml` differ from those in effect (D22) | `limits` |
| `outputs.set` | fact | `siki task set` | `outputs` |
| `milestone.reached` | fact | `siki task milestone` | `milestone` |
| `task.retried` | fact | `siki task retry` | — |
| `project.paused` / `project.resumed` | fact | `siki project pause` / `resume` | — |
| `resource.requested` | fact | `siki resource acquire` | `resources` |
| `resource.released` | fact | `siki resource release` | `resources` |
| `resource.withdrawn` | fact | `siki resource acquire`, when interrupted while waiting (§4.4) | `resources`, `request_seq` |
| `task.started` | decision | run | `token_hash` |
| `task.relaunched` | decision | run (§6.2) | — |
| `resource.granted` | decision | run | `resources`, `request_seq` |
| `task.done` | decision | run, when its pipeline exits 0 | — |
| `task.failed` | decision | run, when its pipeline exits non-zero, is killed, or cannot be started or continued | `exit_code`, or else `error` |

A type is `<noun>.<past participle>`: what the event happened to, then what happened to it. A payload about that noun is under its name, plural for a list (`milestone.reached` → `milestone`, `resource.requested` → `resources`).

- The `plan` of `plan.applied` is `{"tasks": [...]}`, each task with `id`, `title`, `deps`, `vars`, and `priority` written as in the task JSON (§6.3), empty ones and the default priority included.
- `milestone.declared` and `resource.declared` carry the whole list as declared in `siki.yaml`, in declaration order: `milestones` is a list of names, `resources` a list of `{"name", "capacity", "reserved"}`. The `limits` of `limits.set` is every limit, defaults applied (`{"speculation_depth": 1}`). A log without these events has no milestones or resources declared and the default limits, as an empty `siki.yaml` would.
- `request_seq` is the `seq` of the `resource.requested` that a grant or withdrawal settles, so a waiting `acquire` can tell its own request's outcome.
- A `task.failed` carries `exit_code` if the pipeline exited with one, and otherwise `error`: why there is none, for people, such as the signal that killed the pipeline or why it could not be started or continued (§6.2). Its wording may change. One written before `error` existed carries neither.

Replaying an event changes the board as follows. Every event also sets `last_seq`; types siki does not know are skipped (§11.1).

| type | Effect on the board |
|---|---|
| `plan.applied` | Replaces the plan as in §4.6; sets `plan_seq` |
| `milestone.declared` / `resource.declared` / `limits.set` | Replaces the milestones / resources / limits in effect. Reached milestones and holdings stay |
| `outputs.set` | Merges into the task's outputs |
| `milestone.reached` | Adds the milestone to those reached in the attempt |
| `task.retried` | `failed` → `pending`; clears the milestones. Outputs stay |
| `project.paused` / `project.resumed` | Sets / clears `paused` |
| `resource.requested` | Becomes the task's waiting request |
| `resource.released` | Drops those holdings |
| `resource.withdrawn` | Drops the waiting request it names |
| `task.started` | `pending` → `active` with the event's attempt and token hash; clears milestones, holdings, the waiting request, `exit_code`, and `error` |
| `task.relaunched` | Drops the waiting request |
| `resource.granted` | Drops the request it names; adds the resources not already held to the holdings |
| `task.done` | → `done`; drops holdings and the waiting request |
| `task.failed` | → `failed` with the event's `exit_code` and `error`; drops holdings and the waiting request |

The events written with an attempt token are `outputs.set`, `milestone.reached`, `resource.requested`, and `resource.released` (§6.1).

### 5.4 Reading the log: `siki event list`

`siki event list` prints the events in `seq` order, one per line. With `--json` each line is the event as committed, in the envelope of §5.1.

| Flag | Effect |
|---|---|
| `--after-seq <seq>` | Only events after that `seq` |
| `--type <type>` | Only events of that type; repeat for several. A type siki does not define is an error, since a typo would otherwise wait forever |
| `--match <regexp>` | Only events whose committed JSON line matches the regular expression (Go RE2, unanchored), with or without `--json`; repeat to require all |
| `--limit <n>` | Exit after printing `n` events |
| `--follow` | After the existing events, keep printing new ones as they are appended, re-reading the log every second (§12), whether or not run is running. An interrupted follow exits non-zero |

An event is printed when it passes every flag given: one of the `--type`s and all of the `--match`es. `--limit` counts printed events.

To run a command on each event of one type, wait for the next one in a loop. The reader keeps its own cursor; `last_seq` in `siki project show --json` starts it from now:

```sh
after=$(cat cursor 2>/dev/null || siki project show --json | jq -er .last_seq)
while e=$(siki event list --json --follow --after-seq "$after" --type task.failed --limit 1); do
  notify "$(printf '%s\n' "$e" | jq -r .task_id)" || exit 1
  after=$(printf '%s\n' "$e" | jq -er .seq); echo "$after" > cursor
done
```

- **Committed events only.** A line is printed once it is complete. An append that crashed halfway leaves a partial last line, which the next append drops; a reader of the raw file, such as `tail -F`, can glue it onto the next line.
- **The reader owns its cursor.** siki records nothing about who has read what. A reader that saves the last `seq` it handled, after handling it, sees every event at least once across its own restarts.
- **`--type` filters on the contract, `--match` on bytes.** Event types are a public contract (§11.1); the bytes of a line are not: key order, spacing, and escaping may differ between siki versions (this version writes `&`, `<`, and `>` unescaped, so `--match` finds them as written), and a pattern may also match inside a payload, such as a plan or vars. Whoever writes a pattern owns both.
- **Each call reads the log from the start**, skipping to `--after-seq`; the log has no index from `seq` to position (§12).

## 6. Pipelines

### 6.1 Contract

run starts each attempt's pipeline as its own child process, in the directory of `siki.yaml`, with stdin from `/dev/null` and stdout and stderr to `tasks/<task>/<n>/pipeline.log`, where `<n>` is the attempt (a relaunch appends to the same file). The pipeline inherits siki's environment, and siki adds three variables:

| Variable | Content |
|---|---|
| `SIKI_PROJECT` | Project name |
| `SIKI_TASK` | Task ID |
| `SIKI_ATTEMPT_TOKEN` | The attempt token: 128 random bits as 32 hex digits, new for each attempt, the same across relaunches |

Everything else — vars, deps, attempt, dependencies' outputs — is read with `siki task show --json` (§6.3). Child processes inherit the variables, so any adapter, in any language, can call `siki` without arguments.

**Attempt token.** The commands that write for a task (`task set`, `task milestone`, `resource acquire` / `release`) check, under the append lock, that `SIKI_ATTEMPT_TOKEN` is set, that the task is `active`, and that the token is the current attempt's. Otherwise they exit non-zero and name the task and its current attempt. This rejects:

| Writer | Why it is rejected |
|---|---|
| A process left over from an earlier attempt, after a retry | Its token belongs to the earlier attempt |
| A process of a failed attempt, before a retry | The task is not `active` |
| A process that was not given the token, such as a tmux window started without it | No token |

No siki command prints the token (D20). The log holds only its SHA-256 hash (`token_hash` in `task.started`), against which writes are checked; run keeps the token itself in the attempt's `token` file (§8) to pass it on a relaunch. Reads are not checked.

To let an agent report progress itself, pass it the three variables, e.g. `tmux new-window -e SIKI_PROJECT=... -e SIKI_TASK=... -e SIKI_ATTEMPT_TOKEN=...`. Its writes are accepted across relaunches and rejected once the task is retried.

| Exit | Result |
|---|---|
| `0` | `done` |
| non-zero, killed (out of memory, by hand), or cannot be started or continued | `failed`, with the `exit_code`, or an `error` if there was none |
| any exit after run has begun to stop | not recorded; the task stays `active` and is relaunched when run starts again |

A pipeline must:

- **Exit 0 only when the work is final** (e.g. merged), since that is the only way a task becomes `done`. Anything that must happen before dependents start — such as re-examining the plan — goes before the exit, or before the milestone dependents wait for. A pipeline that hands work to a detached process, such as a tmux window, waits for the result rather than exiting.
- **Be idempotent**: re-running it after a relaunch or a retry continues rather than redoes (reuse the worktree and tmux window, don't open a second PR). Idempotency alone covers the side effects of an earlier attempt's leftover processes, such as an agent pushing to a branch, and of orphans after a crash of run (§6.2); the pipeline handles them when it reuses or replaces the window.
- **Not leak the variables into a shared tmux server.** A tmux server copies the environment of the process that started it into every window, so every later window, of any task, would write as this attempt while it lasts; siki cannot detect this. A pipeline that may be the first to start the server starts it with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux ...`.

### 6.2 Process handling

siki observes only its own children: a pipeline is alive while run is waiting for it, and finished when run collects its exit (D18).

**Deciding.** After relaunching (below), run repeats a loop. It appends, in one locked append, a `task.started` for each `pending` task in the plan with nothing in `waiting_for`, in plan order, then a `resource.granted` for each waiting request that can be granted in full, in grant order (§4.4); and spawns the started pipelines. It then waits for a pipeline's exit, which it records as `task.done` or `task.failed`, or for the next poll of the log (§12), and decides again.

**Starting.** Before its first start, run checks that `pipeline[0]` exists and is executable (looked up in `PATH` if it contains no `/`), and refuses to start otherwise, so a typo does not fail every startable task. To start an attempt, run:

1. generates the token and writes it durably to the attempt's `token` file;
2. appends `task.started` with the token's hash;
3. spawns the pipeline, or appends `task.failed` if the spawn fails.

| run crashes or fails | Effect |
|---|---|
| Writing the token file fails | run appends nothing and stops with the error, as when an append fails; the task stays `pending` |
| Crash between 1 and 2 | A token file for an attempt that never started; the next start of that attempt overwrites it |
| Crash between 2 and 3 | An `active` task with no pipeline, which the next run relaunches |

**Process group.** Each pipeline runs in its own process group (`Setpgid`), only to shield it from signals meant for run: Ctrl-C, or closing the terminal, signals the terminal's foreground process group, and pipelines dying from the same signal could have their exits recorded as `failed` before run notices it is stopping. run kills only the pipeline process, never the group.

**Stopping run.** On Ctrl-C or a termination signal, run marks itself stopping and kills its pipelines; their exits are not recorded and their tasks stay `active`. Agents running in tmux windows, outside the pipeline's processes, keep running, and the relaunched pipeline reattaches to them.

**Restarting run.** On start, run relaunches every `active` task: it appends `task.relaunched`, reads the token from the attempt's file, and spawns the pipeline with it; a failed spawn is recorded as for a start. All relaunches are appended before any grant. A relaunch continues the attempt, so dependencies, the pause, and `limits.speculation_depth` are not re-evaluated; milestones, holdings, and the token carry over, and waiting resource requests are dropped (§4.4).

- If the token file is missing or does not match `token_hash`, the attempt cannot be continued: run appends `task.failed` with an `error` saying so, and the human retries it. Any other error reading the file, which may be transient, stops run instead.
- A pipeline that finished while no run watched it is relaunched the same way: the idempotent pipeline finds the result (e.g. the PR merged) and exits at once, so the result is recorded then. A failure repeats and is recorded the same way.

**After a crash of run.** If run itself crashed (killed outright, or panicked), its pipelines were not killed and keep running as orphans. The next run cannot see them and relaunches their tasks, so for a while two pipelines of one attempt may run side by side, both holding the current token; idempotency keeps this harmless (§12). An orphan blocked in `acquire` has its request dropped by the relaunch and exits, so orphans tend to end soon on their own.

**Descendants are the pipeline's job.** siki tracks nothing beyond the pipeline process. A killed pipeline's descendants, such as a `sleep` or a blocked `siki resource acquire`, may keep running; processes started through tmux belong to the tmux server.

### 6.3 Reading state: `--json`

| Call | Output |
|---|---|
| `siki task show <task> --json` | The task (below). `.` means `$SIKI_TASK`; the argument is required, so a human's `siki task show` never silently reads `$SIKI_TASK` |
| `siki project show --json` | The project (below) |
| `siki resource list --json` | One resource per line, each as in the project's `resources` |

Each command builds one view of the board and renders it either as JSON or as text, so the text shows nothing the JSON lacks, except the pipeline's PID: the pid file is not state (§8) and outlives a crash of run, so a script killing that PID could hit a process that reused it (D18). Times are RFC 3339 with the offset they were recorded in, possibly with fractional seconds; compare them as times, not strings.

**Task.**

```json
{"id": "orders-page", "title": "", "priority": "normal", "in_plan": true, "state": "pending", "attempt": 0,
 "deps": [{"task_id": "add-orders-table", "milestone": "ready"}],
 "milestones": [], "resources": [],
 "vars": {"repo": "frontend", "ticket": "tickets/14.md"}, "outputs": {},
 "waiting_for": [{"kind": "dependency", "task_id": "add-orders-table", "milestone": "ready"}]}
```

| Key | Meaning |
|---|---|
| `title`, `deps`, `vars`, `priority` | As in the plan file (§4.1), defaults written out, so the project's tasks can be turned back into a plan and applied. A dependency on `done` has no `milestone` |
| `in_plan` | `false` for history tasks |
| `attempt` | `0` before the first start |
| `milestones` | Those reached in the current attempt |
| `resources` | Those the task holds, each `{"name", "since"}`. Its waiting request appears in `waiting_for` and in the project's `resources` |
| `waiting_for` | What `siki project show` prints as the wait (below) |
| `exit_code` | Only on a `failed` task whose pipeline exited with one |
| `error` | Only on a `failed` task without `exit_code`, saying why, as in `task.failed` (§5.3) |
| `pipeline_log` | Only once an attempt has started: the log of the last attempt that started, so after a retry it names the failed attempt's log until the new attempt starts. The file may not exist if the spawn failed |

`waiting_for` holds, for a `pending` task in the plan, what keeps it from starting; for an `active` task, its waiting resource request; otherwise nothing. Each entry's `kind` names what holds the task back:

| `kind` | Other fields | Holds the task back until |
|---|---|---|
| `dependency` | `task_id`, `milestone` | The `deps` entry it copies is satisfied |
| `speculation_depth` | `task_id`, `milestone`, `depth` | The dependency is `done`: the milestone was reached, but the edge is `depth` deep, beyond `limits.speculation_depth` (§4.3) |
| `resource` | `resources`, `since` | run grants the request made at `since` (§4.4) |
| `pause` | | The project is resumed |

A task's JSON does not embed its dependencies' state; read each with `siki task show <dep> --json`.

**Project.**

| Key | Meaning |
|---|---|
| `name` | The project name |
| `paused` | Whether the project is paused |
| `plan_seq` | The `seq` of the last `plan.applied` (§4.6) |
| `last_seq` | The `seq` of the last event (§5.4) |
| `milestones`, `limits` | Those in effect (D22), defaults applied (`{"speculation_depth": 1}`) |
| `tasks` | Each as above, in plan order, history last |
| `resources` | Those in effect, each as below |

```json
{"name": "open-prs", "capacity": 6, "reserved": 1,
 "holders": [{"task_id": "add-orders-table", "attempt": 1, "since": "2026-12-01T09:12:03Z"}],
 "waiters": [{"task_id": "orders-page", "attempt": 1, "since": "2026-12-01T09:40:55Z"}]}
```

`waiters` is in grant order. `holders` may outnumber `capacity` after `load` lowers it (§4.4).

**Reading values in a pipeline.** Pick values out with `jq -er`, always into a variable, so that `set -e` stops the pipeline on a mistyped path or a failing `siki`; the `workflow` skill (§13) lists the shell pitfalls.

```sh
repo=$(siki task show . --json | jq -er .vars.repo)                    # frontend
base=$(siki task show add-orders-table --json | jq -er .outputs.ref)   # pick a base
pr=$(siki task show . --json | jq -er '.outputs.pr // ""')             # an output that may not be set yet
```

## 7. CLI

Every command sits under the noun it acts on — `project`, `task`, `resource`, or `event` — and each group's subcommands are verbs (D16).

| Command | Used by | Description |
|---|---|---|
| `siki project init [--force]` | human | Write a template `siki.yaml` in the current directory and create the state directory. `--force` re-points an existing state directory at this `siki.yaml` (§8) |
| `siki project load` | human | Make the `milestones`, `resources`, and `limits` in `siki.yaml` those in effect, and print which changed. Rejects changes that the plan or a waiting request still relies on (§4.3, §4.4, D22) |
| `siki project apply <file> [--dry-run] [--base-seq <seq>] [--allow-remove] [--allow-restore] [--json]` | human, planner | Set the plan and print the diff (§4.6) |
| `siki project run` | human | Run the runloop in the foreground. One per project, enforced by `run.lock`. Stop it with Ctrl-C (§6.2) |
| `siki project show [--json]` | human, planner, scripts | One line per task: state, reached milestones, and what it waits for (§6.3) |
| `siki project pause` / `resume` | human | Stop / resume starting tasks. Running pipelines continue, and so do resource grants to them |
| `siki task show <task> [--json]` | human, pipeline, scripts | One task in detail, including its pipeline's PID (§6.3) |
| `siki task set <key=value>...` | pipeline | Write its own task's outputs (§4.5) |
| `siki task milestone <name>` | pipeline | Record that its own task reached a declared milestone (§4.3) |
| `siki task retry <task>...` | human | Return failed tasks to `pending` (§4.2) |
| `siki resource acquire\|release <name>...` | pipeline | Acquire (all at once, blocking) or release resources for its own task (§4.4) |
| `siki resource list [--json]` | human, scripts | Each resource's capacity, holders, and waiters in grant order (§6.3) |
| `siki event list [--after-seq <seq>] [--type <type>]... [--match <regexp>]... [--limit <n>] [--follow] [--json]` | human, scripts | Print the event log, or wait for events to act on (§5.4) |
| `siki completion zsh` | human | Print the zsh completion script, the one shell supported. It completes commands and flags, task IDs for `task show` and `task retry` (failed tasks in the plan only), resources in effect for `resource acquire` / `release`, initialized projects for `--project`, and event types for `--type` (D16) |

**Project resolution** (every command): `--project <name>`, else `$SIKI_PROJECT`, else the nearest `siki.yaml` from the current directory upward.

**Arguments:** flags may come before or after positional arguments, and `--` ends the flags. Every command takes `--help`, and `siki --version` prints the version: the release's, else the one Go recorded at build time (the module version for `go install`, a pseudo-version from git for a build in a clone), else `devel`. Commands a pipeline uses to write its own task (`task set`, `task milestone`, `resource acquire` / `release`) take no task argument; they act on `$SIKI_TASK` and require `$SIKI_ATTEMPT_TOKEN` (§6.1).

**Output:** by default for people, in a format that may change. `--json` prints the public contract (§11.1): `show` and `apply` print one JSON object, `list` one object per line. Every command that reads state takes `--json`, and so does `apply`. Other commands that write print nothing on success, except `project init`, which says where it put the state directory (D14). This includes `project run`: what it decides is in the log, including why a pipeline failed (§5.3), so `siki event list --follow` is the one way to watch it.

**Exit status:** 0 on success, non-zero on failure with the reason on stderr and nothing on stdout. Callers rely only on zero versus non-zero.

## 8. Files

```yaml
# siki.yaml — anywhere: inside a repo, or in a directory of its own for cross-repo projects
name: checkout-v2
pipeline: [./pipeline]
milestones: [ready]
resources:
  - {name: open-prs, capacity: 6}
limits:
  speculation_depth: 1
```

| Key | Required | Default | Meaning |
|---|---|---|---|
| `name` | yes | — | Project name, `[a-z0-9][a-z0-9-]*`. Names the state directory |
| `pipeline` | yes | — | Argument list started once per attempt (§6), without a shell, in the directory of `siki.yaml`. Use `[sh, -c, "..."]` for shell features |
| `milestones` | no | none | Declared milestone names (§4.3) |
| `resources` | no | none | List of `{name, capacity, reserved}`, in declaration order; `reserved` defaults to `0` and must be below `capacity` (§4.4) |
| `limits.speculation_depth` | no | `1` | §4.3 |

An edit to `milestones`, `resources`, or `limits` takes effect with `siki project load`, which records it in the log (D22). `load` compares each key with the one in effect, lists in order and `limits` with defaults applied, and appends one event per key that differs, or nothing; it prints the keys it changed, or that nothing changed. If a change breaks §4.3 or §4.4, it appends nothing and exits non-zero, naming the milestone and the task whose dependency names it, or the resource and the task whose waiting request it affects. It has no `--dry-run`: a rejected load changes nothing, and the change is the edit itself. Until the edit is loaded, `siki project run` on start and `siki project show` warn that `siki.yaml` differs from what is in effect.

Which commands read `siki.yaml`, and what a malformed one does to them, depends on how they find the project. Every parse is strict (below), and a malformed file stays fatal until it is fixed, whether or not it was loaded.

| Command | Reads `siki.yaml` | If it is malformed |
|---|---|---|
| Any command that finds the project from the current directory | The whole file, to learn `name` | Fails |
| `run`, given the project by name | On start, for `pipeline` | Fails |
| `load`, given the project by name | For the declarations | Fails |
| `project show`, given the project by name | To warn of an edit not loaded | Warns, and shows the board |
| Any other command given the project by name, as in every pipeline | Never: the project is found through `config-path` | Unaffected, so a half-saved edit never fails a pipeline's reads and writes |

If `siki.yaml` now names another project than the one it was found by, `run` and `load` refuse: restore the name to keep the project, or run `siki project init` next to the file to start a new one with an empty log.

Unknown keys are an error, so a misspelled key cannot be silently ignored. So is a second YAML document (after `---`) in `siki.yaml` or a plan file, which would otherwise be dropped. The plan is not stored in `siki.yaml`: it lives in the event log, and `plan.yaml` is only the input to `apply` (D6).

```
$XDG_STATE_HOME/siki/<project>/       # default ~/.local/state/siki/<project>/
  config-path                         # absolute path of siki.yaml
  events.jsonl
  events.lock                         # serializes appends to events.jsonl
  run.lock
  tasks/<task>/<n>/pipeline.log       # stdout and stderr of attempt <n>'s pipeline
  tasks/<task>/<n>/token              # attempt <n>'s token, for relaunching; the log holds its hash (§6.1)
  tasks/<task>/pid                    # PID of the running pipeline, for siki task show; not state
```

- `config-path` lets siki find `siki.yaml` when the project is named by `--project` or `$SIKI_PROJECT`, e.g. from a pipeline running in a worktree. A command that finds `siki.yaml` from the current directory refuses to proceed when the state directory of its `name` belongs to a different `siki.yaml`, and `init` refuses to re-point it without `--force`, so two files with the same `name` never share a log (D11). After moving `siki.yaml`, run `siki project init --force` next to it.
- `run.lock` and `events.lock` are file locks, released by the OS when their holders exit, so a crash never leaves a stale lock. Neither is inherited by pipelines.
- A task directory is created when run first starts the task, just before it records `task.started`. A task that never started is deleted when removed from the plan (§4.6), so a reused ID meets an old directory only if run crashed in between; the next start overwrites the token file it left.

## 9. Guarantees

These are the properties siki v1 promises. The implementation is tested against them (M1), and a design change must keep them or say which one it gives up.

1. **Replayable board.** The board, every task and resource included, is a replay of `events.jsonl`; every decision is recorded.
2. **One pipeline per task under one run.** run never runs two pipelines of the same task at once. After a crash of run, an orphaned pipeline may run beside the relaunched one until it exits (§6.2).
3. **Capacity is respected, without deadlock.** A grant never takes a resource above its capacity, nor gives a `normal` task a reserved unit (holders exceed either bound only after `load` lowers `capacity` or raises `reserved`, or `apply` lowers a holder's priority, until enough release), a multi-resource `acquire` is granted all at once or not at all, and acquisition in declaration order, one waiting request per task (§4.4), makes a cycle of waits impossible.
4. **Starts follow the rules.** A task starts only when its dependencies are satisfied (with `limits.speculation_depth` applied) and the project is not paused.
5. **Writes come from the current attempt.** Outputs, milestones, and holdings change only through commands carrying the current attempt's token while the task is `active`, plus apply for `vars`. A process of an earlier attempt cannot write, whether or not it is still running.
6. **Finished results stay.** A `done` task never changes state; its outputs stay readable, including from history.

siki does not guarantee that processes of an earlier attempt have stopped, nor that no external side effect is repeated; those are the pipeline's idempotency (§6.1). Other known limits are in §12.

## 10. Decisions

### D1. The core knows no domain
- **Context:** An earlier design had the scheduler run `gh` and tmux itself, tying it to GitHub and tmux and requiring a real environment to test.
- **Decision:** The core handles tasks, dependencies, resources, and events only. Concrete operations are external commands.
- **Consequence:** The core is fully unit-testable, and switching GitLab for GitHub, headless for tmux, or Codex for Claude means swapping commands. Getting a human's answer to an agent is also the adapters' job: with tmux the human types into the window.

### D2. Event-driven starts, not waves
- **Context:** Running parallel tasks as a batch and moving on when all finish lets the slowest task, and human review, gate everything.
- **Decision:** Re-evaluate on every state change and start whatever has become startable.

### D3. A task's steps live in the pipeline
- **Context:** Wiring a task's steps as event → hook chains scatters the procedure across configuration, which is hard to read and to resume.
- **Decision:** One top-to-bottom script per task. Re-examining the plan before dependents start also happens there, before the exit or the milestone dependents wait for, since those are what start dependents.
- **Rejected:** A stage DSL in the core — the road to a workflow engine.
- **Rejected:** Reporting `done` with a command instead of exit 0. Merge is observable by polling, so the pipeline can wait for it; a reported `done` would leave tasks with no process watching them and let an agent inside the pipeline finalize a task early.

### D4. Declared milestones and speculative start
- **Context:** Building on an unmerged PR needs a "usable but not final" point. Calling it "PR stack" or `pr_open` would put git and GitHub vocabulary into the core. An earlier design made it a fixed `available` state that the pipeline could set, which mixed reported progress into the lifecycle the core owns.
- **Decision:** States are the core's (§4.2). Progress the pipeline reports is a milestone, declared in `siki.yaml` and depended on per edge. The general concept is *speculative start*, as in speculative execution; PR stacks are one realization.
- **Names belong to the project:** the core holds no milestone vocabulary, and one task can expose several points (`ready`, `merged`).
- **Cleared on retry:** outputs persist so that a pipeline can resume, but a failed attempt's progress must not start dependents.
- **Declaration is mandatory:** as with resources (D5), a misspelled milestone in a plan would make dependents wait forever; `apply` rejects it instead.
- **Signal separate from data:** outputs are written with `siki task set` before the milestone. Ordered appends (§5.2) make them visible to every dependent, so no combined command is needed, and there is one way to write outputs.
- **Rejected:** "At most one unfinished dependency" as a core rule. It existed to avoid an ambiguous git base, but in a cross-repo project two speculative dependencies are legitimate, and the core cannot tell repos apart. The plan expresses the intent; the pipeline fails fast if it cannot pick a base.
- **Rejected:** Edges satisfied by an output key (`{task_id: x, output: ref}`). Recording a value would become a start signal, outputs persisting across retries would start dependents on a failed attempt's result, and keys cannot be validated at apply.
- **Rejected:** Un-reaching a milestone. A changed provisional result is published by updating outputs, and dependents follow it (§4.3).

### D5. All capacity limits are resources, acquired by the pipeline
- **Context:** Parallelism, a shared environment, and "don't open more PRs than can be reviewed" look like three features but are all capacity limits.
- **Decision:** One mechanism: named resources with a capacity, acquired and released by the pipeline. One `acquire` may name several resources and is granted all at once.
- **Declaration is mandatory:** with an implicit default capacity, a misspelled name would create a new resource that limits nothing, or leave the intended one held.
- **Naming:** `resource` reads naturally at capacity 1 and N, and declaration and acquisition share one noun. Rejected: `lock` (odd at capacity N), `semaphore` (no holder, anyone may release; verbose), `lease` (implies TTL and renewal, and names the grant rather than the shared thing), `pool` ("acquire a pool" reads poorly).
- **Rejected: static holds in the plan.** An earlier design let a task list `holds`, acquired by the core before start. No concrete use was found for exclusion decided at planning time: conflicts in migrations or lockfiles are resolved at rebase, and a strict order is a dependency. Capacities such as review load matter at a specific step, and only the pipeline knows when to release them. The cost is that a task waiting for a resource is `active` with a running process rather than `pending`; `siki project show` shows the wait.
- **No default parallelism limit:** an implicit `slots` would throttle projects that want everything to run.
- **Repeated acquisition, in declaration order:** forbidding `acquire` while holding resources would prevent deadlock but also forbid holding `open-prs` while briefly borrowing `staging`. Requiring declaration order prevents deadlock and keeps that use: no task ever waits for a resource declared before one it holds, so a cycle of waits cannot form. One waiting request per task is needed too, because requests that wait side by side can be granted out of order: a task holding `a` could request `c` and `b` concurrently, be granted `c`, and wait for `b` while holding it. `resources` is a list rather than a mapping because YAML mappings are unordered and tools that rewrite them may reorder keys.
- **Checked, not documented:** a pipeline that breaks the order works until two tasks happen to interleave, and then hangs both. The check needs only the task's holdings and whether it already has a request waiting.
- **Rejected: deadlock detection.** With capacities above 1 it needs resource-allocation-graph reduction, and it only reports a hang that the order check prevents.

### D6. The event log is the single source of truth, plan included
- **Context:** Several processes rewriting one state file corrupt it, and we need restart recovery and an audit trail.
- **Decision:** An append-only `events.jsonl`; the board is its replay. The plan is part of it (`plan.applied`), so a plan file and the log can never disagree.
- **Envelope:** fixed fields plus a `data` payload, following CloudEvents. A flat layout was rejected: payload fields could collide with envelope fields added later, Go decoding would need one all-optional struct or a double decode, and per-type unknown-field checks would be lost.
- **One event per change:** vars changes live only in `plan.applied`. A `task.vars_set` beside it would record the same change twice, and splitting `plan.applied` into per-task events would let a reader observe half an apply.
- **Only what replay needs:** facts outside the log, such as exit codes and lock states, are inputs to decisions and are not recorded themselves (§5.2). Events that change no state, such as "run stopped this pipeline", are not recorded either. `task.relaunched` stays because it drops the attempt's waiting request, and it also serves audits.
- **Rejected:** SQLite (unreadable with `cat`/`jq`, unnecessary at this scale); GitHub Issues (violates D1).

### D7. Many reporters, one decider
- **Context:** Pipelines, adapters, and the human all report changes, but two processes deciding starts or grants would double-allocate.
- **Decision:** File-locked appends; validation under the lock; decisions only from run, which also observes its pipelines' exits.

### D8. Pipelines are children of run; restarts relaunch them
- **Context:** A merge can take days, and siki will restart in the meantime. An earlier design put a shim per attempt between run and the pipeline, so that pipelines outlived run, exits were recorded while run was down, and cancels could always kill; it needed launch numbers, a readiness handshake, two locks, and a six-way reconciliation table.
- **Decision:** run starts pipelines as its children, kills them when it stops, and relaunches them when it starts again (§6.2). This is cheap because the agents doing the work run in tmux, outside the pipeline's processes: the pipeline is a thin waiting script, and the idempotent relaunch reattaches to the same window.
- **Cost:** a process that is not run's child — an orphan after a crash, or a descendant that survives a kill — can be neither observed nor killed by siki (§12).
- **Rejected:** The shim, for its complexity. Identifying orphans by process ID (D18), or by an inherited lock (D20).

### D9. The plan is applied declaratively and validated by the core
- **Context:** An LLM planner may produce a broken plan, and dependencies are only predictions that drift during implementation. An earlier design had propose / approve / reject commands.
- **Decision:** One `siki project apply` of the desired plan, validated by the core. The same command covers the initial plan, replanning, and manual edits.
- **Approval belongs to whoever applies:** a human reading `--dry-run`, or a replan script that shows the diff to the human, for example in an interactive agent session. The core holds no approval state.
- **Guards against unattended mistakes:** replanning runs inside pipelines, often concurrently and sometimes without a human. Apply therefore rejects a plan based on a stale read (`--base-seq`), and asks for an explicit flag before dropping unfinished work (`--allow-remove`) or bringing back a history task by its ID (`--allow-restore`), the mistakes a planner makes silently. Dropping `done` tasks needs no flag, since planners do it routinely.
- **Apply works in every state:** blocking edits to running or finished tasks would forbid legitimate fixes such as correcting a ticket path. Changes to `deps` affect only future attempts, because they only gate starts.

### D10. The boundary is the CLI plus three environment variables
- **Context:** Passing everything via environment variables (`SIKI_BASE`, `SIKI_DEPS`, ...) fixes a wide contract and duplicates what the CLI can answer. Removing them entirely leaves a pipeline's subprocesses unable to tell which task they belong to.
- **Decision:** Only `SIKI_PROJECT`, `SIKI_TASK`, and `SIKI_ATTEMPT_TOKEN` (D20); everything else via `siki task show --json` and `siki project show --json`. Environment variables pass through any language's subprocess calls and can be handed to tmux explicitly, so indirect callers work without extra plumbing.
- **No per-attempt naming:** with no cleanup hooks, reusing worktrees and windows across attempts is safe and is simply part of idempotency.
- **Rejected:** A `KEY=value` output for `eval` (vars may come from agents — command injection); embedding a jq engine (an external `jq` suffices).

### D11. The project is the unit; state lives outside repositories
- **Context:** Per-repo `.siki/` tied the core to git, had no natural home for cross-repo work, and could be wiped by `git clean -xdf`.
- **Decision:** A project is a `siki.yaml` anywhere plus state under `$XDG_STATE_HOME/siki/<project>/`. Which repo a task works in is just a var.
- **One run per project, resources per project:** the human decides how many projects run at once, so a shared cross-project daemon is unnecessary. Adapters namespace worktrees and branches by project to avoid collisions when two projects touch one repo.
- **Name collisions are refused** via `config-path` (§8), rather than hashing the path into the state directory, which would lose the state whenever `siki.yaml` moves.

### D12. Vars and outputs are separate
- **Context:** With one shared map, a planner regenerating the plan from stale state could overwrite a pipeline's newer `ref`. "Last writer wins" does not prevent that, and restricting writers by task state forbade legitimate plan edits.
- **Decision:** `vars` come only from the plan, `outputs` only from the task's own pipeline. Conflicts become structurally impossible, and apply can touch any state.
- **Values are strings** so that a single value can always be printed raw.

### D13. Speculation depth is a separate limit
- **Context:** Stacking PRs under an `open-prs` limit bounds how many PRs are open, not how deep the stack gets: six open PRs can be one six-deep stack, and a review change at the bottom forces rework through all of them. Making edges wait for `done` statically in the plan is conservative: it keeps waiting even after an ancestor merges early.
- **Decision:** One project-level `limits.speculation_depth`, evaluated at runtime. It is a structural limit, not a capacity, so it does not belong in resources.
- **Default 1:** unlimited by default would allow exactly the deep stacks this limit exists to prevent.
- **Cost:** whether a milestone edge is honored depends on runtime state, so `siki project show` must show this wait reason.

### D14. Output is for people by default; `--json` is the contract
- **Context:** An earlier design had `status` for people and `get` for scripts, which printed JSON or a single raw value at a dot-separated path. The names did not say which was which, the two showed different things, and the path syntax was a small query language beside `jq`, which pipelines needed anyway.
- **Decision:** One command per target and view prints for people, and `--json` prints the public contract (§7, §11.1). Each command builds one view and renders it as JSON or text, so the JSON carries everything the text shows, except the PID (§6.3), and scripts never parse text. Anything a script may need goes into the JSON, where it only grows; the text may change freely.
- **Wire values are mapped, not copied:** `state`, the `kind`s in `waiting_for` and apply's `changes`, and `fields` are spelled out where the view is built, so renaming a core constant cannot change the contract. Values are snake_case like keys. A wait's `kind` names what holds the task back; a change's `kind` is a verb using the terms of §4.6.
- **The plan's own shape where the plan shows through:** reading the plan with `show` and applying it again is a supported round trip.
- **Names come from §2 and are read in context:** the project's `milestones` and `resources` are those in effect (D22); a task's are those it has reached and holds. A declared thing is identified by `name`; a field that refers to one is named for it (`task_id`, `milestone`).
- **References are `task_id`:** a task's own identifier is `id`. This leaves `task` free for embedding a task object later, and extends to `project_id` for cross-project dependencies.
- **A seq says so:** a key or flag whose value is a `seq` ends in `seq`, and `--base-seq` takes apply's `base_seq` under the same name. Otherwise `base` could be read as a git base in a replan script, and `--after` would leave no name for filtering events by time.
- **The view lives with the CLI, not the core:** the core's types hold what must not be printed (the token's hash), name things for the rules rather than for readers, and are free to change; the log path comes from the state directory, which the pure core does not know. Wording for people lives there too.
- **One object per target:** a task's JSON holds its own definition and state, not its dependencies', which keeps the contract small.
- **Rejected:** JSON by default (humans type these commands most; a pipeline writes `--json` once, in a template). A raw-value path argument: it saved `jq` only for values that are always set, and its "missing path is an error" check is what `jq -e` gives. Keeping `get` beside `show --json`: two names for one contract.

### D15. Go, single binary
- A long-running runloop, process management, and file locking, distributed as one binary. External dependencies limited to a YAML parser and a CLI parser (`urfave/cli/v3`). File locks use `flock(2)` directly, since siki is Unix only (§1.2).
- **CLI parser:** it gives every command its own `--help`, leaves room for shell completion, and has no dependencies of its own at run time. The stdlib `flag` alone needed a hand-written parser to accept flags after positional arguments, and offered neither.

### D16. CLI grouped by noun, with nothing at the top level
- **Context:** A flat command set mixed targets: `siki pause [task]` and `siki status [task]` switched between the project and one task on an optional argument.
- **Decision:** Every command goes under the noun it acts on, with verbs as subcommands. No command changes its target on an optional argument.
- **The one exception is `siki completion zsh`:** like `--help`, it acts on no target and only describes the CLI itself, so no noun fits it.
- **Rejected:** Keeping the everyday commands (`init`, `apply`, `run`, `show`) at the top level. It saved typing but split project commands between two places.

### D17. A thin core, with glue written by agents
- **Context:** The thin core leaves most of the work to pipelines and adapters: worktrees, tmux, review, rebase, and merge detection. That looks like a high barrier to adoption, but coding agents write such glue in minutes, and it differs between projects anyway.
- **Decision:** A feature enters the core only if glue cannot do it reliably: invariants under concurrency and crashes (serialized appends, all-or-nothing grants, relaunching pipelines across restarts), and decisions that need the whole project's state (starts, grants, speculation depth). Convenience goes to `contrib/` or to the agent.
- **Consequence:** The user's work shifts from writing pipelines to checking that generated ones keep the contract (§6.1). The `workflow` skill of the plugin (§13) gives that contract as a checklist and a relaunch test at each step boundary. `contrib/` holds reference implementations to adapt, not a library to depend on.

### D18. Minimal dependence on OS process semantics
- **Context:** Process groups, signals, process-ID reuse rules, and Linux-only facilities (subreaper, cgroups, parent-death signals) differ between systems, are hard to test, and still miss the processes that matter most: agents under tmux belong to the tmux server.
- **Decision:** siki relies on four things only: starting a child in a new process group and collecting its exit code, killing it, and file locks held by siki's own processes. Liveness is run waiting for its own child; commands are argument lists, not shell strings. The new process group only keeps terminal signals away from pipelines (§6.2); siki never signals the group.
- **Rejected:** Killing process groups, SIGTERM-based shutdown, identifying orphans by process ID, start time, and boot time, and inherited locks as a liveness signal (D20).
- **Consequence:** siki does not track or stop a pipeline's descendants, and cannot see an orphan after a crash of run (§12).

### D19. A minimal v1, extended compatibly
- **Context:** Earlier drafts included cancel, automatic retry, hooks, and per-task pause. Reviews kept finding races between them: a cooperative cancel against a retry, an asynchronous cleanup hook against the next attempt, a leftover process against new writes. Each fix added a rule, and each rule added interleavings.
- **Decision:** v1 contains only what the requirements need. A running task is stopped by killing its pipeline and becomes `failed`; every retry is the human's; there are no hooks. What was left out is listed in §11.
- **Consequence:** stopping a task takes two steps (pause, kill), and cleanup after a stop is the human's. Both are acceptable while one person drives a project from tmux.

### D20. Stale writers are fenced, not stopped
- **Context:** An earlier design passed each attempt a file lock as descriptor 3 and treated a held lock as "some process of the attempt is alive". It missed agents in tmux and children of languages that close extra descriptors, and still cost a wait state for orphans, extra rules for a blocked `acquire`, and a descriptor that a shell's `exec 3>` silently broke.
- **Prior art:** Temporal, AWS Step Functions, Airflow, and GitHub Actions do not prove that a previous attempt's processes are gone. They issue a token per attempt, reject writes that carry an old one, and leave repeated side effects to idempotency; Temporal documents that a timed-out activity keeps running and only its completion is refused. Kleppmann's fencing tokens state the general rule: the store rejects stale writers, because no lock can stop them.
- **Decision:** Each attempt gets a random token; write commands accept only the current attempt's, checked under the append lock (§6.1). Liveness is run observing its own children (D8).
- **Random, never printed:** the attempt number is readable with `siki task show`, so a process whose write was rejected could rebuild it, as an agent trying to be helpful is likely to do. An equality check against the log suffices, so the token needs no ordering, unlike fencing tokens checked by a store that does not know the current value.
- **Per attempt, not per launch:** a relaunch keeps the token, so agents given it keep writing across restarts of run. The cost is that an orphan after a crash keeps writing too (§6.2).
- **Kept beside the log, hashed in it:** run keeps the token in the attempt's directory (§8) and records only its hash, so validation stays a function of the board (§9.1) and the log, which people and agents read, holds no secret. If the file is lost anyway, the attempt fails rather than getting a new token, since a new token would be a retry the human did not ask for (§6.2). The file protects nothing from the same user (§1.2).
- **Rejected:** the token itself in `task.started`, which would make every reader of the log responsible for leaving it out.
- **Consequence:** retries start without waiting, and the rule "agents must not call siki" is unnecessary: an agent may write if given the token, and loses the ability when the task is retried.

### D21. Events are read by subscribing, not delivered by hooks
- **Context:** The human wants to hear when a task fails or finishes. A pipeline cannot report its own death (killed, out of memory, never started), so glue inside it cannot do this reliably. Hooks run by run, as earlier drafts had them, would have to deliver facts appended while run is down, so run would keep a cursor, retry deliveries, and record `hook.failed`: a delivery service inside the one decider, which a slow hook could stall.
- **Decision:** The log is already an ordered, append-only stream. `siki event list` exposes it, and readers keep their own cursor (§5.4). The core takes what glue gets wrong: printing committed lines only, and the plumbing a shell loop needs to act on one event at a time (`--type`, `--match`, `--limit`, a non-zero exit when interrupted, `last_seq`). Filtering with `jq` behind `--follow` needs `--unbuffered` and still leaves a loop that ignores Ctrl-C.
- **The cursor stays with the reader:** storing who has read what would bring back the delivery service.
- **For observing, not driving:** a reader notifies or records. A loop that starts a task's next step on an event rebuilds the hook chains D3 rejects, and one that decides for the project competes with run (D7).
- **Filters:** `--type` matches exactly and rejects unknown types, for the common loop that waits on one type. `--match` lets a reader filter on any field without `jq`; unlike `--type`, a pattern that can never match is not caught. Rejected: replacing `--type` with `--match`, which would make the common loop depend on bytes that are not a contract; a flag per field (`--task`, ...), which grows with every field and still cannot reach a payload.
- **Naming:** `event` is one of the four things the core handles (§1), so it gets a noun of its own (D16).
- **Rejected:** `siki project watch`, which reads as watching state and would need a second command for a one-shot read; `siki log` at the top level (D16); `siki project log`, since "log" also names `pipeline.log`; `siki project show --follow`, whose snapshots miss transitions between polls, such as a failure retried at once; `--until`, which reads as printing everything up to a match; cleanup on events, which races the next attempt (D19).

### D22. Declarations take effect with `siki project load`, recorded in the log
- **Context:** Each process read `siki.yaml` on its own, so after an edit run and the commands disagreed: an `acquire` of a newly declared resource was accepted but never granted until run restarted, a reordered list could let two tasks wait on each other, breaking D5, and dropping a milestone or resource still in use went unchecked. Milestones and resources validate writes and decide grants, and limits decide starts, so they are board state, not configuration read in passing.
- **Decision:** `siki.yaml` stays the only input for declarations, and `siki project load` the only way it reaches the board: under the append lock it checks `siki.yaml` against the board and appends `milestone.declared`, `resource.declared`, or `limits.set` for each key that changed. Every process reads the milestones, resources, and limits in effect from the board, never from `siki.yaml`. A log that records none has none declared and the default limits, as an empty `siki.yaml` would.
- **The plan's shape:** a file is the input, one command validates it against the board and appends, and the log is the truth (D6, D9). Editing `siki.yaml` without loading it is like editing `plan.yaml` without applying it, except that a malformed `siki.yaml` stops run and `load`, which read it, and commands that find it from the current directory, which read `name`; pipelines, which name the project, are unaffected (§8).
- **Validated both ways:** `apply` checks the plan against the milestones in effect, and `load` checks the milestones against the plan, so the plan names only declared milestones (§4.3). `load` also keeps every waiting request grantable and in declaration order (§4.4). It accepts what the tasks involved can still finish: a dropped resource that is held can be released, a relaunched pipeline can repeat an `acquire` of it or a milestone it already reached, and a lowered capacity waits for releases. Which milestones and resources a pipeline will name later cannot be checked; such a pipeline fails, and the human replans and retries (§12).
- **One event per key:** `milestones`, `resources`, and `limits` are each validated alone, and a resource list as a whole, since its order is what prevents deadlock. So an event carries one key's whole value, and only keys that changed are appended. `load` validates every key before appending any, and appends its events in one locked append; a crash may commit only a prefix of them (§5.4), which is consistent because the keys are independent, and the warning of §8 shows the rest is missing. `limits` is a mapping of values set rather than a list of things declared, hence `limits.set`; its noun is the key itself, since no single thing is named.
- **`limits` too,** although only run decides with it: `siki project show` reports the waits it causes, and from the board it shows the depth run uses, not one edited since. A changed `speculation_depth` applies to starts after it; relaunches never re-evaluate it (§6.2).
- **Any time, by the human:** run decides from the board on every poll, so a load takes effect without a restart. Pipelines are not meant to call `load`: a planner that did would adopt a half-done edit. run on start and `siki project show` warn while `siki.yaml` differs from what is in effect (§8), but run does not refuse to start: an edit waiting to be loaded must not force the human to settle the plan before restarting run.
- **Naming:** `load` rather than `reload`, since the first load is no different from later ones. Rejected: `declare`, since `siki project declare` reads as declaring the project.
- **Rejected:**
  - Adopting when run starts: until run first starts, commands would have to read `siki.yaml` instead; every edit would need a restart, which relaunches every pipeline; and nothing could be refused without keeping the project from running.
  - Adopting on every poll of run: an edit is adopted before the human applies a plan that uses it, and nobody watches run's output for a rejection.
  - Making `project apply` adopt: planners inside pipelines call it.
  - Recording at `init`: it writes an empty template that the human then edits, so a load is needed anyway.
  - A snapshot file written by run: state that validates writes belongs in the log (D6).
  - One event for all keys: it would record unchanged keys, while each key is validated alone.
  - One type with a `kind` in `data`: the payload's shape would no longer follow from the type, and `--type` could not select it (D6, §5.4).

### D23. Urgent tasks use reserved units
- **Context:** A resource such as `open-prs` can stay full for days while its holders wait for review. A task added in the middle, such as a hotfix, then waits behind them, so replanning cannot react to what matters now. Ordering the waiters does not help, since none of them is granted until a holder releases. Raising the capacity with `load` does not help either: the new unit goes to the oldest waiter. A pipeline that skips `acquire` for urgent work gets through, but its load is then invisible to the resource.
- **Decision:** A task has a `priority`, `normal` or `high`, set in the plan. A resource may reserve units of its capacity for `high` tasks. `high` requests are granted first, and only they may take a reserved unit (§4.4).
- **Reserved within capacity, not overflow above it:** `capacity` remains the most holders a resource ever has, so guarantee 3 keeps its meaning, and the declaration says how far urgent work may go. The cost is that reserved units stay idle while no `high` task needs them: that is what lets an urgent task start at once.
- **In the plan, not in `acquire`:** urgency is the human's call. In the plan it shows in apply's diff for approval (§4.6) and survives relaunches; a flag on `acquire` would let a pipeline, or the agent in it, declare itself urgent.
- **Per task, not per resource:** the plan does not mention resources (§4.1, D5). A task says how urgent it is; each resource says how much it keeps for urgent tasks.
- **An enum:** `normal` and `high` cover the need found. A value may be added later (§11.1), which a boolean would not allow and an integer would make meaningless without thresholds.
- **Reserved below capacity:** a `normal` request can always be granted eventually, so `load` need not check waiting requests against `reserved`.
- **Consequence:** `high` tasks overtake `normal` ones in every queue, so a stream of them can keep a `normal` request waiting (§12). The log format goes to 2, since an older siki would ignore `priority` and `reserved` and grant into reserved units (§5.1).
- **Rejected:** an integer priority; granting above capacity; reserving units for particular tasks by name, which ties `siki.yaml` to one plan.

## 11. Later features and compatibility

### 11.1 Compatibility rules

v1 commits to these rules so that later versions can add features without breaking pipelines, scripts, or logs. "v1" names the feature set this document specifies; releases implementing it are numbered 0.x. From 0.1.0 on, releases follow these rules. Until 1.0, a release may break one where it must: it then bumps the minor version and lists the break, with how to migrate, under **Breaking** in `CHANGELOG.md`.

1. **Values may be added.** Task `state` and `priority`, event `type`, the `kind`s in `waiting_for` and apply's `changes`, and apply's `fields` may gain new values (e.g. `canceled`). Readers of the `--json` output and of `events.jsonl` must tolerate values they do not know. siki itself does not replay a log it might misread: a value that changes the board comes with a new log format (§5.1), which an older siki refuses. Inputs are another matter: `siki event list --type` accepts only the types the running version defines, so a script naming a newer type fails on an older siki instead of waiting forever.
2. **JSON only grows.** Fields of the JSON that `--json` prints — task, project, resource, event, and apply — are only ever added, never renamed or removed. `siki event list --json` prints each event as committed, so fields added later reach readers through an older siki.
3. **New features default to v1 behavior.** A new `siki.yaml` key, when absent, behaves exactly like v1.
4. **New checks are opt-in.** A check that could reject what v1 accepts applies only when the caller provides the new input.
5. **Reserved names.** `canceled`, `siki task cancel`, `siki task pause`, `hooks`, and `retry` are reserved for the features below.

### 11.2 Candidates

| Feature | What it adds | How it stays compatible |
|---|---|---|
| Cancel (`siki task cancel`) | A `canceled` state, a cooperative stop with a grace period, and cleanup | New state value (rule 1). A cancel must first be made not to race a retry or the cleanup of the next attempt |
| Automatic retry (`retry.max_attempts`) | Retrying a failed task without the human | Absent means no automatic retry (rule 3) |
| Hooks (`hooks`) | Commands run on events, declared in `siki.yaml` | Absent means no hooks (rule 3). Runs in a process apart from run, reading `siki event list` with its own cursor (D21). Cleanup hooks must first resolve the race with the next attempt (D19) |
| Per-task pause (`siki task pause`) | Holding back one task | New command and event; no change to project pause |
| `siki project stop`, `siki task suspend` | Stopping every pipeline at once; pausing a running task | New commands |
| Answering agents through siki (`answer`, `needs-input`) | A channel for headless setups | New commands and events |
| Dependencies across projects (`project/task`) | Cross-project plans | New dependency form; `task_id` is joined by `project_id` (D14) |
| `siki task deps`, `siki project list` | Conveniences | New commands |

## 12. Open questions and known limits

- **Orphans after a crash of run** (§6.2): until an orphan exits, two pipelines of one attempt run side by side and both can write. A crash of run is rare (a normal stop kills the pipelines), and an orphan spends nearly all its time in waits that only read, such as polling for a merge. It matters only if both reach the same side effect: ensure-style steps make that harmless too, except for two checks of "is there a PR?" landing within the same second. The human can find orphans by their environment (`SIKI_TASK`). Making them exit with run would need parent-death signals, which only Linux has (D18).
- **Declarations a pipeline still uses:** `load` cannot see which milestones and resources a pipeline will name next. Dropping one that a running pipeline later reports or acquires, or reordering resources so that its next `acquire` breaks the order, fails its task (D22). The human replans and retries.
- **Verifying agent-written pipelines:** a step that is not idempotent repeats on every relaunch after it, so one relaunch per step boundary finds it; the `workflow` skill (§13) gives that test. What it misses is a stop between a side effect and its record, a window of seconds in a task that lasts days, whose cost is a duplicate the human removes by hand. A test mode that kills pipelines at random points rarely lands in such a window and is not planned; reconsider it if real projects report repeated side effects that the relaunch test passed.
- **Failure after a milestone:** dependents that started speculatively keep running on the failed result. The human can stop them (§4.2) if that waste matters.
- **Final milestones and speculation depth:** every milestone edge counts toward `limits.speculation_depth`, including milestones that mark a final result, such as `merged` before a production check. If that throttles chains needlessly, let a milestone be declared non-speculative (e.g. `milestones: {ready: {}, merged: {speculative: false}}`), accepting the current list form as well.
- **Log growth:** snapshots and compaction when needed. A process that reads the board again and again, run and a waiting `siki resource acquire`, keeps the board it replayed and the position it read to, and replays only the events appended since; it notices a log that was replaced or shortened and replays it from the start, but not one rewritten in place to at least the same length, which siki never does. Every other command, and each such process when it starts, still replays the whole log, and `siki event list` reads it from the start on every call, so a long log slows a loop that waits for one event at a time. Compaction must keep `--after-seq` working, or fail for a `seq` compacted away; it must never skip events silently.
- **Change detection:** poll every second; fsnotify if load matters.
- **Starvation:** because grantable requests overtake ones that cannot be granted yet, a request for several resources can wait indefinitely while smaller ones keep taking units. Likewise, `high` requests overtake `normal` ones, so a steady stream of them keeps `normal` requests waiting, although only for the units both may take: reserved units are never theirs (D23). Add aging, or stop overtaking, if it bites.

## 13. Implementation and layout

v1 is built in these phases. M1–M3 are done. M4 and M5 are done in part: the `plan` skill writes and revises plans, but no example pipeline replans before its dependents start, and `claude-tmux-github` follows a dependency by merging, not by rebasing.

| Phase | Scope | Done when |
|---|---|---|
| M1 | Core: event log, Reduce / Decide, milestones and speculation depth, resources, pipeline processes and attempt tokens, `project` / `task` / `resource` / `event` commands | The guarantees in §9 hold in scenario tests, including one for each point at which run stops or crashes (§6.2), using a dummy pipeline that sleeps and calls `siki task set` / `milestone` and `siki resource acquire` / `release`. Explicit scenarios rather than random ones, so that every failure reproduces |
| M2 | `contrib/`: git worktree + tmux + claude adapters | One task is implemented in a worktree, and the human can attach and intervene |
| M3 | `contrib/`: check, independent review session, gh | One task goes from implementation to PR to merge detection |
| M4 | Planner and replanning in the pipeline | A plan is generated from tickets and revised before dependents of each merged task start |
| M5 | Speculative start in `contrib/`: base selection, and following the dependency (a merge, or a rebase where squash merges are required) | Depth-1 speculation follows its dependency through review fixes and merge |

```
cmd/siki/            # CLI entry point; the views that --json prints, the public contract (D14)
internal/event/      # event types, jsonl read/write
internal/core/       # Reduce / Decide, write validation, plan diff against the board (pure)
internal/store/      # the board as the replayed log; validate-then-append under the append lock
internal/plan/       # plan parsing, validation, cycle detection
internal/config/     # siki.yaml parsing and validation (no I/O)
internal/name/       # name and key patterns (§4, §8)
internal/runloop/    # appending decisions, pipeline processes, relaunching
internal/lock/       # file locks for run.lock and appends (the OS-specific piece)
internal/project/    # project resolution, state directory
contrib/adapters/    # reference adapters (shell scripts), one per tool, acting on the current task
contrib/examples/    # pipelines that combine them, named for the adapters they use, e.g. claude-tmux-github/; quickstart/ uses none
.claude-plugin/      # marketplace.json: this repository is a Claude Code plugin marketplace
plugins/siki/        # the siki plugin: skills/{workflow,plan,troubleshoot}; docs/ and contrib/ link to ../../ so skills cite the design and copy contrib instead of duplicating them
```
