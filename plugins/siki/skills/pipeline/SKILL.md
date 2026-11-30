---
name: pipeline
description: Write, adapt, review, or test a siki pipeline — the command in `siki.yaml` (`pipeline:`) that siki runs once per task attempt — together with the milestones and resources it uses. Use this whenever the user wants to wire git worktrees, tmux, coding agents, CI, or PR tooling into siki, write or fix the script siki starts per task, design a project's `siki.yaml`, or check that a pipeline survives restarts and retries, even if they only say "make siki run my agents".
---

# Writing a siki pipeline

siki starts the pipeline once per attempt, and the pipeline does everything concrete: it sets up a workspace, runs the agent, opens the PR, and waits for the merge. siki only decides when it starts and records what it reports. A pipeline usually looks fine on its first run. It breaks on the second, after run restarted or the task was retried. Most of this skill is about making the second run right.

The authoritative contract is §6 of siki's design, `${CLAUDE_PLUGIN_ROOT}/docs/design.md`. Before writing a pipeline from scratch, read that chapter: `sed -n '/^## 6\./,/^## 7\./p' "${CLAUDE_PLUGIN_ROOT}/docs/design.md"`. Other chapters you may need:

- §4.3–§4.5: milestones, resources, and outputs.
- §7: the commands.
- §8: `siki.yaml`.

Read them the same way, by changing the chapter numbers.

## 1. What siki gives the pipeline

- It runs `pipeline` from `siki.yaml` as an argument list, without a shell. It runs in the directory of `siki.yaml`, with stdin from `/dev/null` and output to `tasks/<task>/attempt-<n>.log` in the state directory. Nothing can prompt interactively.
- It sets three environment variables: `SIKI_PROJECT`, `SIKI_TASK`, and `SIKI_ATTEMPT_TOKEN`. Child processes inherit them, so any adapter can call `siki` with no arguments.
- Everything else is read through the CLI:
  - `siki task get . vars.<key>` for inputs.
  - `siki task get <dep> outputs.<key>` for dependencies' results. A key not yet set is an error.
  - `siki task get . attempt` for the attempt number.
  - For an output that may not be set yet, read the object into a variable, then look the key up: `o=$(siki task get . outputs)`, then `printf '%s\n' "$o" | jq -r --arg k <key> '.[$k] // ""'`. `.[$k]` also works for keys such as `pr-url` that jq cannot parse bare. Assigning first makes a failing `siki` fail the pipeline; in a pipe or inside `[ "$(...)" ]` the shell ignores it. Don't use `|| echo …`: it hides every error.

## 2. Design `siki.yaml` with the pipeline

- **`milestones`**: one name per point dependents may start from, such as `ready` when the PR is open. Report it after the outputs dependents need, because appends are ordered (§5.2).
- **`resources`**: one per capacity, such as `agents` for parallel agents, `open-prs` for review load, or `staging`. A task may acquire only resources declared after those it holds. Declare long-held ones first, for example `open-prs` before a briefly borrowed `staging`.
- **`limits.max_speculation_depth`**: how deep tasks may stack on provisional results (default 1).

## 3. Shape: a top-to-bottom script of idempotent steps

Write each step as "ensure": look for its result first, and act only if it is missing. Record progress in outputs, because outputs persist across relaunches *and* retries, while milestones and holdings belong to the attempt.

```sh
#!/bin/sh
set -eu
repo=$(siki task get . vars.repo)
branch="siki/$SIKI_PROJECT/$SIKI_TASK"     # named by task, never by attempt

siki resource acquire agents
wt=$(ensure_worktree "$repo" "$branch")     # reuse if it exists
run_agent_and_wait "$wt"                    # see §4
siki resource release agents                # don't hold it through review

siki resource acquire open-prs
o=$(siki task get . outputs)
pr=$(printf '%s\n' "$o" | jq -r '.pr // ""')
[ -n "$pr" ] || pr=$(find_or_open_pr "$branch")   # look on the forge first, not just in outputs
siki task set pr="$pr" ref="$branch"
siki task milestone ready                   # after the outputs dependents read

wait_until_merged "$pr"                     # poll; may take days
exit 0                                      # the only way the task becomes done
```

Keep the steps readable in one file (§10 D3). Put long helpers in separate scripts that the pipeline calls.

## 4. The rules, and what breaks without them

| Rule | Without it |
|---|---|
| Exit 0 only when the work is final, such as merged | Dependents waiting for `done` start on unfinished work. There is no other way to report `done` |
| Wait for detached work, such as an agent in tmux; don't exit and let it finish alone | The task is `done` or `failed` while the agent is still working |
| Every step continues rather than redoes: reuse the worktree, window, and branch; look up an existing PR before opening one | A restart of run kills and relaunches every pipeline. Each relaunch opens another PR or resets the work |
| Check external state, not only outputs, before a side effect | A crash between the side effect and `siki task set` repeats it. After a crash of run, an orphan may run the same step at the same moment (§6.2) |
| Acquire resources in declaration order, one `acquire` at a time | `acquire` rejects the request, which rules out deadlock |
| Release a resource as soon as its step is done | A task waiting days for review holds a unit others need |
| Start a shared tmux server with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux …` | The server copies this attempt's variables into every later window. Other tasks' agents then write as this task, and siki cannot detect it |
| Pass the variables to an agent's window explicitly (`tmux new-window -e SIKI_PROJECT=… -e SIKI_TASK=… -e SIKI_ATTEMPT_TOKEN=…`) only if the agent should write to siki | It cannot report. If it should not report, leave them out |
| Never print the token or derive one. Read nothing from `events.jsonl` | A stale process would write as the current attempt, defeating the fencing (§6.1) |
| Re-read deps' outputs after a long `acquire` | A dependency may have failed or published a new `ref` while you waited |

**Waiting for an agent in tmux.** The pipeline must block until the agent is done, across relaunches. A robust signal is an output that names the commit the agent asks to be checked. The agent runs `siki task set submitted="$(git rev-parse HEAD)"`, and the pipeline polls until `submitted` equals `HEAD` with a clean tree. Before asking for another round, for example after a review, clear it (`siki task set submitted=`), so that an unchanged commit does not end the next wait at once. Because the signal is keyed by commit, a retry resumes past work the agent already submitted, as outputs are meant to (§4.5). A leftover agent of an earlier attempt cannot end the wait, because its write carries a stale token. Don't use `tmux wait-for`: it does not survive a relaunch. `${CLAUDE_PLUGIN_ROOT}/contrib/adapters/siki-claude` (`start`, `wait`) implements this; copy it rather than rewrite it.

**Retrying from scratch** instead of resuming: the human bumps a var such as `vars.restart`. The pipeline records the value it ran with (`siki task set restart=…`), and when that differs from the var, it ignores the other outputs (§4.5).

**Following a provisional dependency.** If the task started on a dependency's milestone, that dependency may publish a new `ref` after review fixes, and later merge. Rebasing onto it is this pipeline's job (§4.3). If there are two unfinished dependencies in one repo, fail fast instead of guessing a base.

## 5. Test the second run, not just the first

Test against a throwaway project with a small plan. Wherever possible, replace slow external steps, such as waiting for a merge, with something that can be triggered by hand.

1. **Relaunch.** Start `siki project run`, let a task get past a side effect (for example, the PR opened), stop run with Ctrl-C, and start it again. The relaunched pipeline must continue: the same worktree, no second PR, and `siki task status` showing the same attempt.
2. **Retry.** Make a task fail after some progress (`kill <pid>` from `siki task status`), then run `siki task retry <task>`. The new attempt must pick up from the recorded outputs. A process of the old attempt that calls `siki task set` must be rejected.
3. **Every step boundary.** Repeat step 1 with a stop right after each side effect. The pipeline is idempotent only if every boundary is.
4. **Read the log** at `tasks/<task>/attempt-<n>.log` for every attempt you ran. Relaunches append to the same file.

When reviewing an existing pipeline, walk the table in §4 line by line. For each violation, report the line, the scenario that triggers it (restart, retry, crash, or concurrent tasks), and the fix.
