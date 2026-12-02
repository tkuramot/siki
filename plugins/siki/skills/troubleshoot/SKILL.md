---
name: troubleshoot
description: Diagnose a siki project that is stuck or misbehaving and propose the fix — a task that stays pending or active, a failed task, a `siki resource acquire` that hangs or is dropped, a rejected `siki task set` / `milestone` ("attempt token is not the current attempt's", "not active", "SIKI_ATTEMPT_TOKEN is not set"), dependents that don't start, `siki project run` refusing to start, an "event log written by a newer siki" error, or duplicate work after a crash. Use this whenever the user asks why a siki task is waiting, failing, or not starting, or pastes a siki error, even if they don't say "troubleshoot".
---

# Troubleshooting a siki project

siki keeps its whole state in an event log and can explain most waits itself. Diagnose by reading what siki reports, find the evidence, and then propose a fix. Don't guess from the symptom alone.

The authoritative behavior is siki's design, `${CLAUDE_PLUGIN_ROOT}/docs/design.md`. The chapters that matter here:

- §4: states, dependencies, and resources.
- §6.1–§6.2: the attempt token, relaunch, and crashes.
- §8: the state directory.
- §12: known limits.

When a case below does not settle it, read only the chapter you need, e.g. `sed -n '/^## 6\./,/^## 7\./p' "${CLAUDE_PLUGIN_ROOT}/docs/design.md"`.

## Ground rules

- **Changing the project is the human's decision.** Retrying a task, killing a pipeline, pausing or resuming, applying a plan, and `project init --force` all change what siki does next. Retrying is explicitly the human's call (§4.2). Investigate freely, then propose the command and why, and run it only when the user agrees.
- **Never edit `events.jsonl`.** The board is a replay of it, and run trusts it. A hand edit can break every guarantee siki makes.
- **Never work around a rejected write with a stored token.** run keeps each attempt's token in `tasks/<task>/<n>/token` so that it can relaunch with it. Copying it into a process to "fix" a rejected write defeats the fencing that keeps stale processes from corrupting the task (§6.1). Never read that file.

## 1. Take a snapshot

```sh
siki project show            # one line per task: state, milestones, what it waits for
siki resource list           # holders and waiters per resource, with times
siki task show <task>        # deps, held resources, outputs, attempt, pid, log path
pgrep -fl 'siki project run' # is run alive? show cannot tell you
```

Check whether run is alive first. Nothing starts and no resource is granted while it is down, yet `siki project show` looks the same either way.

## 2. Match the symptom

### A pending task

| WAITING FOR shows | Cause | What to check or propose |
|---|---|---|
| nothing | run is not running. Or the task became startable less than a second ago | `pgrep`. Propose starting `siki project run` in its own terminal |
| `project paused` | Someone ran `siki project pause` | `siki project resume`, if the pause is no longer wanted |
| `waits for x to be done`, and x is `failed` | Dependents of a failed task wait until the human acts | Diagnose x first. Then retry it, or change the plan so the edge goes away |
| `waits for x to be done`, and x is `active` or `pending` | Normal | Follow x |
| `waits for x to reach m` | x's pipeline has not reported `m` in its current attempt | x's log, and whether its pipeline calls `siki task milestone m` at all. A retry clears milestones |
| `waits for x to be done (speculation depth N)` | The milestone edge is deeper than `limits.speculation_depth`, so it waits for `done` (§4.3) | Working as configured. Options: wait, or raise the limit in `siki.yaml` |

A task marked `(history)` is not in the plan and never starts. Add it back with `siki project apply --allow-restore` if that is what the user wants.

### An active task

| Situation | Cause | What to check |
|---|---|---|
| `waits for resource r` | Every unit is held, or run is down | `siki resource list`. Often a holder finished its heavy work but never released, holding the unit through a days-long wait for review. That is a pipeline bug; release earlier. A request for several resources can also be overtaken indefinitely by smaller ones (§12) |
| Nothing waited for, no progress | The pipeline is in one of its own steps, or waiting on a detached agent | `siki task show` → `pid` and `log`, or `pipeline_log` in its `--json`. Tail the log. Look at the agent's tmux window |
| No `pid` line | No pipeline is running for it: run is down, or it has not relaunched yet | Start run. It relaunches every `active` task |

### A failed task

`siki task show <task>` shows `exit code`, or `error` when there is none, and the log path. Read the end of the log.

- **`error` instead of an exit code**: the pipeline was killed (by hand, or out of memory: the signal is named), could not be started, or could not be continued after run restarted, because its attempt's token file was missing or did not match (§6.2). A missing or non-executable `pipeline[0]` is refused before the first start. A failure recorded by an older siki may carry neither.
- **A non-zero exit**: the pipeline's own error. Fix the cause before proposing `siki task retry <task>`. The retry starts a new attempt with a new token, keeps outputs, and clears milestones and holdings.

### A write that was rejected

| Message | Cause |
|---|---|
| `SIKI_ATTEMPT_TOKEN is not set` / `SIKI_TASK is not set` | The process was not started by run and was not given the variables. Typically an agent in a tmux window opened without `-e SIKI_PROJECT=… -e SIKI_TASK=… -e SIKI_ATTEMPT_TOKEN=…` |
| `task x (attempt n) is failed, not active` (or `done`, `pending`) | The write came after the task finished or failed. A leftover process |
| `the attempt token is not the current attempt's (attempt n)` | A process from an earlier attempt, still running after a retry. This is siki working as designed. The fix is to stop or restart that process under the new attempt, not to give it the new token by hand |
| `cannot acquire a while holding b, which is declared after it` | The pipeline acquires out of declaration order (§4.4). Reorder the `resources` list in `siki.yaml` (long-held first) and run `siki project load`, or reorder the pipeline's acquires |
| `resource "x" is not declared` / `milestone "x" is not declared` | The name is not in effect. If `siki.yaml` declares it, it was not loaded: `siki project load`. If a load dropped it while the pipeline still used it, the task fails; restore it or change the pipeline, then retry (§12) |
| `already waits for …; acquire one request at a time` | The pipeline runs two `acquire`s concurrently |
| `the request for … was dropped because the task was relaunched or finished` | Expected after run restarts: the relaunched pipeline acquires again |

**Writes that succeed but land on the wrong task** are the one failure siki cannot catch: outputs or milestones appear on a task that never wrote them. The cause is a tmux server started by a pipeline. It copied that pipeline's `SIKI_*` variables into every later window (§6.1). Check with `tmux show-environment -g | grep SIKI_`. The fix is to start the server with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux …`, and to restart the affected windows.

### run itself

| Message | Cause and fix |
|---|---|
| `event log written by a newer siki: … upgrade siki` | A newer siki has appended to the log, and this one cannot replay it correctly (§5.1). Every siki that touches the project must be at least that new. If only pipelines' writes fail, the pipeline finds an older siki first on `PATH`: compare `which -a siki` and each one's `siki --version`, and propose upgrading or removing the old one. Going back to the older siki is not possible; never edit the log to get there |
| `another siki project run is running` | Only one run per project. Find it with `pgrep -fl 'siki project run'` |
| `project x belongs to <path>, not <path>` | Two `siki.yaml` files share a name, or the file moved. If it moved, run `siki project init --force` next to it. Otherwise rename one project |
| `project x is not initialized` | Run `siki project init` next to `siki.yaml` |
| `<path> names project y, not x; …` | `name` in `siki.yaml` was changed. Restore it to keep project `x`; `siki project init` there starts a new project `y` with an empty log |
| `<path>: …` (a YAML or validation error) | `siki.yaml` is malformed, perhaps saved mid-edit. It stops `run`, `load`, and commands run without `--project` or `$SIKI_PROJECT`; pipelines are unaffected. `project show` reports it as `warning: <path>: …` and still shows the board |
| `warning: … in siki.yaml not in effect; run siki project load` | `siki.yaml` was edited but not loaded. Loading is the human's decision (§10 D22) |
| `task … milestone … is not declared; declare it in siki.yaml and run siki project load` | `apply` checks the plan against the milestones in effect. Load first, or drop the edge |
| `task x depends on milestone m of y; apply a plan without that dependency before dropping it` | `load` refuses to drop a milestone the plan names (§4.3). Apply a plan without the edge, then load |
| `task x (attempt n) waits for resource r; it cannot be dropped …` / `… which the new order puts before it` | `load` refuses to drop a resource a waiting request names, or a new order that request breaks (§4.4). Load again once the request is granted or withdrawn |

### Duplicate work, such as two PRs for one task

This is most likely a step that is not idempotent: it repeats on every relaunch or retry, for example because it checks only an output, or no state at all, before opening a PR. Look for the repeated step in `pipeline.log` and in the pipeline, and fix it to look for the existing PR first; the `workflow` skill's relaunch test reproduces it.

If the step already checks external state, and run crashed (killed outright, not stopped with Ctrl-C), an orphan may have run the step beside the relaunched pipeline (§6.2). Find processes of a task by their environment:

- macOS: `ps eww -ax | grep 'SIKI_TASK=<task>'`
- Linux: `grep -l 'SIKI_TASK=<task>' /proc/*/environ`

The pid file of a crashed run may be stale. Stop the orphan, close the duplicate by hand, and leave the pipeline as it is: two checks landing within the same second are rare.

## 3. Read the history when the board is not enough

```sh
siki event list --json | jq -c 'select(.task_id == "<task>")'                   # one task's history
siki event list --type task.failed                                              # every failure, with its exit code or error
siki event list --json | jq -c 'select(.type | startswith("resource.")) | select(.task_id == "<task>")'
```

The pipeline's output is at the log path that `siki task show` shows.

Typical findings: a `task.relaunched` that dropped a waiting request, a `task.retried` after which old writes started failing, or a `plan.applied` that changed deps.

## 4. Report

Say what is stuck, why, and the evidence (the status line, log excerpt, or event). Then give the options, with the command for each and who should decide. If the root cause is in the pipeline, such as a missing release or a non-idempotent step, point to the line and name the rule it breaks.
