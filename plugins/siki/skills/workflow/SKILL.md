---
name: workflow
description: Design, generate, change, review, or test a siki workflow — the directory with `siki.yaml`, the pipeline siki runs once per task attempt, its adapters and agent prompts, a starter `plan.yaml`, and a README, in the style of `contrib/examples/`. Use this whenever the user wants to set up siki for their repository or team, make siki run their agents, use siki with GitLab, Codex, zellij, Jira, or their CI, move a workflow to other tools, add or change a pipeline step, milestone, or resource, make a pipeline resume instead of redoing work after a relaunch or retry, or review a pipeline or adapter against siki's contract, even if they never say "workflow" or "pipeline".
---

# Composing and maintaining a siki workflow

A workflow is a directory like `contrib/examples/claude-tmux-github/`: everything needed to run one kind of task end to end in one environment. siki only decides when each task starts and records what the pipeline reports. The workflow decides what a task does, and whether siki's scheduling actually pays off. A workflow that waits for `done` everywhere, or holds an agent slot through days of review, runs no faster than a shell loop.

A pipeline usually looks fine on its first run. It breaks on the second, after run restarted or the task was retried. So the job has two halves: fit the user's real process onto siki's features, and make every script right on the second run.

## 0. Start where the request is

The sections build on each other, but not every request needs all of them. Asking a user about their process when they only want a script checked wastes their time, so pick the entry point first:

- **No workflow yet** (no `siki.yaml`): all of it, from §1.
- **The process changes** (other tools or forge, a new review step, a new scarce resource, a different meaning of "done"): read the existing workflow first, then §1 and §2 for what changes only, then §3–§5.
- **A pipeline or adapter to fix, extend, or review**, with the process unchanged: read it, then §3, and §5 to test. Go back to §2 only if the change turns out to need a new milestone or resource.

Material in this plugin:

- `${CLAUDE_PLUGIN_ROOT}/contrib/examples/`: the workflows to start from. Read the closest one in full, README included, before writing anything.
- `${CLAUDE_PLUGIN_ROOT}/contrib/adapters/`: one script per tool. Copy them and adapt them; don't write new ones from scratch.
- `${CLAUDE_PLUGIN_ROOT}/skills/plan/SKILL.md`: how to write the plan once the workflow exists.
- `${CLAUDE_PLUGIN_ROOT}/docs/design.md`: the authority. Read single chapters, e.g. `sed -n '/^## 6\./,/^## 7\./p'` for §6, the pipeline contract, which you should read before writing a pipeline from scratch. Also useful: §4.3–§4.5 (milestones, resources, outputs), §7 (commands), §8 (`siki.yaml`).

This material follows siki's main branch and may describe commands or flags newer than the installed siki. Before relying on one, check it in `siki <command> --help`; if it is missing, tell the user which siki is installed (`siki --version`) and that the workflow needs a newer one, instead of working around it.

## 1. Learn the environment by looking, then ask

Inspect before asking. The user should only answer what the machine cannot tell you.

```sh
git -C <repo> remote -v; git -C <repo> symbolic-ref refs/remotes/origin/HEAD
command -v siki git jq tmux zellij gh glab claude codex aider
gh api 'repos/{owner}/{repo}' --jq '{allow_merge_commit, allow_squash_merge, allow_rebase_merge, delete_branch_on_merge, allow_auto_merge, private}'
ls <repo>/.github/workflows <repo>/.gitlab-ci.yml 2>/dev/null
```

Then ask about the process, in the user's terms rather than siki's:

1. Where do tasks come from (issues, a ticket tracker, a list), and what identifies one?
2. Who implements, and does the human want to watch or steer the agent live?
3. What review happens before a human looks: an agent reviewer, tests, CI?
4. When is the human's part over, and how do they signal it? Prefer a signal they already give on the forge (Ready for review, approve, a label) over a siki command.
5. When is the work final: merged, deployed, verified?
6. What is scarce: agent sessions, human review attention, a staging environment, CI minutes, API quota?
7. Which repository settings can change? Merge method and branch auto-deletion decide how stacking works (§2).

For a new workflow, also settle where it lives. A directory of its own next to the clone keeps the files out of the repository and works across repositories; inside the repository suits a team that wants to version it. Ask if unclear.

## 2. Map the process onto siki

Go through this table with the user's answers. Each row is a siki strength; skip a row only when the process has no use for it, and say why. The last column is the decision this workflow makes; §3 has the rules each decision must follow.

| siki feature | Question that finds it | In the workflow |
|---|---|---|
| Event-driven start (D2) | Which tasks truly need another's result? | Edges only where needed. Everything else starts at once |
| Milestone + speculative start (§4.3) | Is there a point where the work is good enough to build on, before it is final? Usually: reviewed and pushed, draft PR open | `milestones: [ready]`, with `ref` as the output dependents build on. The pipeline must choose its base from the dependency (below) |
| Resources (§4.4) | What would hurt if too many tasks did it at once? | One resource per capacity: `agents` held only while implementing, `open-prs` from the moment a human sees the work until the merge, `staging` borrowed briefly |
| Exit only when final (§6.1) | What does "done" mean to dependents? | The final signal the pipeline blocks on: merge, a deploy check |
| Outputs persist across retries (§4.5) | What must a restarted pipeline not redo? | The steps whose result is recorded, such as `submitted`, `reviewed`, and `ref` |
| Attempt token (§6.1, D20) | Which processes may write to siki? | The implementing agent only, so it can report. Reviewers and shared servers get none |
| Human intervention (§1.1) | Where does the human act? | On the forge and in the agent's window. The pipeline waits on that external state. Pause, stop, retry, and replan are the escape hatches |

**Choosing a base for speculative start.** The milestone pays off only if the pipeline builds on the dependency's branch. Reuse the `base()` function of claude-tmux-github: the branch of an unmerged dependency in the same repository, otherwise the default branch. It fails on two unmerged dependencies in one repository, because there is no single base to start from. Call it again after each fetch, because the dependency may merge while the task waits.

**How a stack lands.** This depends on the repository's merge settings, so decide it from what §1 found:

- Merge commits plus branch auto-delete: GitHub retargets stacked PRs on merge, and no rebase is needed (the example's path).
- Squash or rebase merges required: after the dependency merges, rebase with `git rebase --onto origin/<default> <old-dependency-tip>`, then force-push the task's own branch. Record the old tip as an output before the merge, so a relaunch can still find it.
- No forge (local only): `ready` is "reviewed and committed on its branch". The human merges locally, and the pipeline waits for its branch to be reachable from the default branch (`git merge-base --is-ancestor`).

Show the user the mapping before writing files: the milestones, the resources with capacities and who holds them when, the human's touch points, and what "done" means. A sequence diagram in the style of the example's README works well. Agree on it first, because every file follows from it.

## 3. The pipeline contract

The authority is §6 of the design. This section is that contract as a checklist, with what breaks without each rule.

### What siki gives the pipeline

- It runs `pipeline` from `siki.yaml` as an argument list, without a shell. It runs in the directory of `siki.yaml`, with stdin from `/dev/null` and output to `tasks/<task>/<n>/pipeline.log` in the state directory. Nothing can prompt interactively.
- It sets three environment variables: `SIKI_PROJECT`, `SIKI_TASK`, and `SIKI_ATTEMPT_TOKEN`. Child processes inherit them, so any adapter can call `siki` with no arguments.
- Everything else is read through the CLI:
  - `siki task show <task> --json` prints the task as JSON (`.` is this task); pick values out with `jq -er`, always into a variable: `repo=$(siki task show . --json | jq -er .vars.repo)`.
  - `-e` makes jq exit non-zero on `null` and on empty input, so a mistyped path and a failing `siki` both stop the pipeline under `set -e`. That holds only for an assignment or a command on its own; inside `[ "$(...)" ]` the shell ignores it.
  - `.vars.<key>` for inputs, `.attempt` for the attempt number, and `siki task show <dep> --json | jq -er .outputs.<key>` for dependencies' results.
  - For an output that may not be set yet, give a default: `jq -er '.outputs.<key> // ""'`, or `.outputs["pr-url"]` for keys that jq cannot parse bare. A mistyped key then reads as unset, and only a test that sets the output catches it. Don't use `|| echo …`: it hides every error.
  - A list that may be empty, such as `.deps[]`, makes `jq -e` fail; assign the JSON to a variable first, then read the list with `jq -r`.

### Rules for `siki.yaml`

- **`milestones`**: one name per point dependents may start from, such as `ready` when the PR is open. The pipeline reports it after the outputs dependents need, because appends are ordered (§5.2). Renaming one strands tasks that recorded the old name: an edge on the new name waits for their `done`, with no error. Only a task's own pipeline can record a milestone, so have it record the new name when it relaunches past that point, or let such tasks finish first.
- **`resources`**: one per capacity. A task may acquire only resources declared after those it holds, so declare long-held ones first, for example `open-prs` before a briefly borrowed `staging`. Give a resource that stays full for days, such as `open-prs`, `reserved: 1` so a `high`-priority task can still get through.
- **`limits.speculation_depth`**: how deep tasks may stack on provisional results (default 1).
- **Load after every edit**: these three take effect only with `siki project load` (§10 D22), right after `siki project init` too. Dropping a milestone or resource that a running pipeline still uses fails its task.

### Rules for every script

| Rule | Without it |
|---|---|
| Exit 0 only when the work is final, such as merged | Dependents waiting for `done` start on unfinished work. There is no other way to report `done` |
| Wait for detached work, such as an agent in tmux; don't exit and let it finish alone | The task is `done` or `failed` while the agent is still working |
| Every step continues rather than redoes: reuse the worktree, window, and branch; look up an existing PR before opening one | A restart of run kills and relaunches every pipeline. Each relaunch opens another PR or resets the work |
| Check external state, not only outputs, before a side effect | A stop between the side effect and `siki task set` repeats it. The window is short, but the check is cheap and also covers an orphan after a crash of run (§6.2) |
| Acquire resources in declaration order, one `acquire` at a time | `acquire` rejects the request, which rules out deadlock |
| Release a resource as soon as its step is done | A task waiting days for review holds a unit others need |
| Start a shared tmux server with `env -u SIKI_PROJECT -u SIKI_TASK -u SIKI_ATTEMPT_TOKEN tmux …` | The server copies this attempt's variables into every later window. Other tasks' agents then write as this task, and siki cannot detect it |
| Pass the variables to an agent's window explicitly (`tmux new-window -e SIKI_PROJECT=… -e SIKI_TASK=… -e SIKI_ATTEMPT_TOKEN=…`) only if the agent should write to siki | It cannot report. If it should not report, leave them out |
| Never print the token or derive one. Never read `tasks/<task>/<n>/token` in the state directory | A stale process would write as the current attempt, defeating the fencing (§6.1) |
| Re-read deps' outputs after a long `acquire` | A dependency may have failed or published a new `ref` while you waited |

**Waiting for an agent in tmux.** The pipeline must block until the agent is done, across relaunches. A robust signal is an output that names the commit the agent asks to be checked. The agent runs `siki task set submitted="$(git rev-parse HEAD)"`, and the pipeline polls until `submitted` equals `HEAD` with a clean tree. Before asking for another round, for example after a review, clear it (`siki task set submitted=`), so that an unchanged commit does not end the next wait at once. Because the signal is keyed by commit, a retry resumes past work the agent already submitted, as outputs are meant to (§4.5). A leftover agent of an earlier attempt cannot end the wait, because its write carries a stale token. Don't use `tmux wait-for`: it does not survive a relaunch. `siki-claude` (`start`, `wait`) implements this.

**Retrying from scratch** instead of resuming: the human bumps a var such as `vars.restart`. The pipeline records the value it ran with (`siki task set restart=…`), and when that differs from the var, it ignores the other outputs (§4.5).

**Following a provisional dependency.** If the task started on a dependency's milestone, that dependency may get new commits after review fixes, and later merge. Bringing them into the task is this pipeline's job (§4.3). With merge commits, merge the dependency's branch whenever the agent is idle (`git merge-base --is-ancestor` tells whether it is needed), as claude-tmux-github does; this rewrites nothing already pushed or commented on. Otherwise see "How a stack lands" above.

## 4. Write the files

For a new workflow, copy the closest example, then change only what the environment requires. Keep the example's layout and file names, so that the user can compare the workflow with upstream later. For a change, edit the files in place and keep their layout.

```
<workflow>/
  siki.yaml          # name, pipeline, milestones, resources
  pipeline           # one top-to-bottom script of idempotent steps
  adapters/          # copies of contrib adapters, plus new ones
  prompts/           # what the agent and the reviewer are told
  plan.yaml          # two or three sample tasks that show each edge kind
  README.md          # same sections as the example's
```

Vendor the adapters into `adapters/` and put them first on `PATH` at the top of the pipeline (`PATH="$(pwd)/adapters:$PATH"`), so that the workflow does not depend on where the plugin is installed. contrib is a reference to copy, not a library (D17).

**The pipeline** is one top-to-bottom script of idempotent steps, readable in one file (§10 D3). Write each step as "ensure": look for its result first, and act only if it is missing. Record progress in outputs, because outputs persist across relaunches *and* retries, while milestones and holdings belong to the attempt. The shape, with adapter calls standing in for the steps:

```sh
#!/bin/sh
set -eu
here=$(pwd)
PATH="$here/adapters:$PATH"
repo=$(siki task show . --json | jq -er .vars.repo)
issue=$(siki task show . --json | jq -er .vars.issue)
branch="siki/$SIKI_PROJECT/$SIKI_TASK"     # named by task, never by attempt

siki resource acquire agents
cd "$repo"
b=$(base)                                   # §2; an assignment, so that set -e stops on failure
wt=$(siki-worktree ensure "$b"); cd "$wt"   # reuse if it exists
siki-claude start "$(cat "$here/prompts/implement.md")"
siki-claude wait                            # blocks across relaunches (§3)
siki resource release agents                # don't hold it through review

siki resource acquire open-prs
pr=$(siki-gh ensure-draft "$branch" "$b" "$issue")   # looks on the forge first, not just in outputs
siki task set ref="$branch"
siki task milestone ready                   # after the outputs dependents read

until [ "$(siki-gh state "$branch")" = MERGED ]; do sleep 60; done   # poll; may take days
exit 0                                      # the only way the task becomes done
```

The example's pipeline adds what this sketch leaves out: `base()`, the push, a relaunch after the milestone skipping straight to the wait, review rounds, relaying the human's PR reviews to the agent, following the dependency, and merging on approval.

**Writing a new adapter** for a tool contrib does not cover, such as `glab`, `codex`, or `zellij`: copy the adapter for the closest tool and keep its conventions. The rules of §3 apply to adapters as much as to the pipeline. In addition:

- It is named `siki-<tool>`, wraps one tool, and acts on the current task through `SIKI_PROJECT` and `SIKI_TASK`. The header comment lists each subcommand and its exit codes.
- `ensure` subcommands find before they create, keyed by project and task, never by attempt.
- `wait` subcommands poll external state, tolerate transient failures, and exit non-zero only on a terminal failure, such as a PR closed without merging.
- Reads are retried, writes are not: a lost response to "create PR" must not open a second one.
- A terminal multiplexer adapter starts its server with the `SIKI_*` variables stripped, and replaces a window from an earlier attempt when it hands the variables to the agent's window (see `siki-tmux`).

Check the real CLI before relying on a flag (`glab mr create --help`, `codex --help`). Don't write adapter calls from memory.

**Prompts** tell the agent exactly one way to report (`siki task set submitted=…`), and forbid what belongs to the pipeline or the human: opening, readying, or merging the PR, and any other siki command. Back this up with the agent's own permission settings where the tool has them, as `siki-claude start` does with `--allowedTools`/`--disallowedTools`.

**The README** has the example's sections: the workflow in a sentence, Flow (sequence diagram), What it shows (siki feature → where), Requirements (tools and repository settings, with the reason for each), Usage, Outputs, Adapters, and Known limits. Known limits matter most: write down every case the workflow does not handle, such as a failed dependency stalling its stack, rather than leave it for the user to find. Update it with every change to the process.

## 5. Test the second run, then hand over

1. `sh -n` every script, and `shellcheck` if it is installed.
2. Walk the table in §3 over the pipeline and each adapter. Fix every violation.
3. Run against a throwaway project with a small plan before real work. Stub the slow or external steps (merge, CI, the agent) with something you can trigger by hand, such as a fake adapter earlier on `PATH`. Then:
   1. **Relaunch.** Start `siki project run`, let a task get past a side effect (for example, the PR opened), stop run with Ctrl-C, and start it again. The relaunched pipeline must continue: the same worktree, no second PR, and `siki task show` showing the same attempt.
   2. **Retry.** Make a task fail after some progress (`kill <pid>` from `siki task show`), then run `siki task retry <task>`. The new attempt must pick up from the recorded outputs. A process of the old attempt that calls `siki task set` must be rejected.
   3. **Every step boundary.** Repeat the relaunch with a stop right after each side effect. The pipeline is idempotent only if every boundary is.
   4. **Read the log** at `tasks/<task>/<n>/pipeline.log` for every attempt you ran. Relaunches append to the same file.
4. If you could not run something, for example because a tool is not installed here, say exactly what was not run, and give the user the commands to run it.

Then hand over, according to the request:

- **A review**: for each violation, the line, the scenario that triggers it (restart, retry, crash, or concurrent tasks), and the fix.
- **A change**: what changed and why, which rows of §3 you checked, and the tests of step 3 you ran.
- **A new workflow**: what it does in two sentences, the decisions you made on their behalf (capacities, the merge path, the review rounds), the repository settings to change, and the first commands to run (`siki project init`, `siki project apply plan.yaml --dry-run`, `siki project run`). Writing the real plan is the plan skill's job.
