---
name: workflow
description: Design and generate a complete siki workflow for the user's own environment — a directory with `siki.yaml`, the pipeline, agent prompts, adapters, a starter `plan.yaml`, and a README — in the style of `contrib/examples/`. Use this whenever the user wants to set up siki for their repository or team, asks "how do I use siki with GitLab / Codex / zellij / Jira / our CI", wants an example like claude-tmux-github but for their tools, or wants their agents-on-tickets process to start work earlier, cap review load, or survive restarts, even if they never say "workflow".
---

# Composing a siki workflow

A workflow is a directory like `contrib/examples/claude-tmux-github/`: everything needed to run one kind of task end to end in one environment. siki only decides when each task starts. The workflow decides what a task does, and whether siki's scheduling actually pays off. A workflow that waits for `done` everywhere, or holds an agent slot through days of review, runs no faster than a shell loop.

Your job is to fit the user's real process onto siki's features, then generate the files and prove that they survive a second run.

Material in this plugin:

- `${CLAUDE_PLUGIN_ROOT}/contrib/examples/`: the workflows to start from. Read the closest one in full, README included, before writing anything.
- `${CLAUDE_PLUGIN_ROOT}/contrib/adapters/`: one script per tool. Copy them and adapt them; don't write new ones from scratch.
- `${CLAUDE_PLUGIN_ROOT}/skills/pipeline/SKILL.md`: the pipeline contract as a checklist (its §4 table) and the relaunch/retry test (its §5). Every generated pipeline must pass both.
- `${CLAUDE_PLUGIN_ROOT}/skills/plan/SKILL.md`: how to write the plan once the workflow exists.
- `${CLAUDE_PLUGIN_ROOT}/docs/design.md`: the authority. Read single chapters, e.g. `sed -n '/^## 4\./,/^## 5\./p'`.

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
7. Which repository settings can change? Merge method and branch auto-deletion decide how stacking works (§3).

Also settle where the workflow lives. A directory of its own next to the clone keeps the files out of the repository and works across repositories; inside the repository suits a team that wants to version it. Ask if unclear.

## 2. Map the process onto siki

Go through this table with the user's answers. Each row is a siki strength; skip a row only when the process has no use for it, and say why. The last column is the decision this workflow makes. The rules that decision must follow, such as when to report a milestone or in which order to declare resources, are in the pipeline skill's §2 and §4, so apply them from there.

| siki feature | Question that finds it | In the workflow |
|---|---|---|
| Event-driven start (D2) | Which tasks truly need another's result? | Edges only where needed. Everything else starts at once |
| Milestone + speculative start (§4.3) | Is there a point where the work is good enough to build on, before it is final? Usually: reviewed and pushed, draft PR open | `milestones: [ready]`, with `ref` as the output dependents build on. The pipeline must choose its base from the dependency (below) |
| Resources (§4.4) | What would hurt if too many tasks did it at once? | One resource per capacity: `agents` held only while implementing, `open-prs` from the moment a human sees the work until the merge, `staging` borrowed briefly |
| Exit only when final (§6.1) | What does "done" mean to dependents? | The final signal the pipeline blocks on: merge, a deploy check |
| Outputs persist across retries (§4.5) | What must a restarted pipeline not redo? | The steps whose result is recorded, such as `submitted`, `reviewed`, and `ref` |
| Attempt token (§6.1, D20) | Which processes may write to siki? | The implementing agent only, so it can report. Reviewers and shared servers get none |
| Human intervention (§1.1) | Where does the human act? | On the forge and in the agent's window. The pipeline waits on that external state. Pause, stop, retry, and replan are the escape hatches |

**Choosing a base for speculative start.** The milestone pays off only if the pipeline builds on the dependency's branch. Reuse the `base()` function of claude-tmux-github: the branch of an unmerged dependency in the same repository, otherwise the default branch. Fail on two unmerged dependencies in one repository. Call it again after each fetch, because the dependency may merge while the task waits.

**How a stack lands.** This depends on the repository's merge settings, so decide it from what step 1 found:

- Merge commits plus branch auto-delete: GitHub retargets stacked PRs on merge, and no rebase is needed (the example's path).
- Squash or rebase merges required: after the dependency merges, rebase with `git rebase --onto origin/<default> <old-dependency-tip>`, then force-push the task's own branch. Record the old tip as an output before the merge, so a relaunch can still find it.
- No forge (local only): `ready` is "reviewed and committed on its branch". The human merges locally, and the pipeline waits for its branch to be reachable from the default branch (`git merge-base --is-ancestor`).

Show the user the mapping before writing files: the milestones, the resources with capacities and who holds them when, the human's touch points, and what "done" means. A sequence diagram in the style of the example's README works well. Agree on it first, because every file follows from it.

## 3. Generate the directory

Copy the closest example, then change only what the environment requires. Keep the example's layout and file names, so that the user can compare the workflow with upstream later:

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

**Writing a new adapter** for a tool contrib does not cover, such as `glab`, `codex`, or `zellij`: copy the adapter for the closest tool and keep its conventions.

- It is named `siki-<tool>`, wraps one tool, and acts on the current task through `SIKI_PROJECT` and `SIKI_TASK`. The header comment lists each subcommand and its exit codes.
- `ensure` subcommands find before they create, keyed by project and task, never by attempt.
- `wait` subcommands poll external state, tolerate transient failures, and exit non-zero only on a terminal failure, such as a PR closed without merging.
- Reads are retried, writes are not: a lost response to "create PR" must not open a second one.
- Anything long-lived and shared, such as a terminal multiplexer server, is started with the three `SIKI_*` variables stripped. Hand them to the agent's window explicitly, replacing a window from an earlier attempt (see `siki-tmux`).
- An agent adapter's `wait` blocks on an output the agent sets, compared against something attempt- or commit-specific, as `siki-claude wait` compares `submitted` with `HEAD`.

Check the real CLI before relying on a flag (`glab mr create --help`, `codex --help`). Don't write adapter calls from memory.

**Prompts** tell the agent exactly one way to report (`siki task set submitted=…`), and forbid what belongs to the pipeline or the human: opening, readying, or merging the PR, and any other siki command. Back this up with the agent's own permission settings where the tool has them, as `siki-claude start` does with `--allowedTools`/`--disallowedTools`.

**The README** has the example's sections: the workflow in a sentence, Flow (sequence diagram), What it shows (siki feature → where), Requirements (tools and repository settings, with the reason for each), Usage, Outputs, Adapters, and Known limits. Known limits matter most: write down every case the workflow does not handle, such as a failed dependency stalling its stack, rather than leave it for the user to find.

## 4. Verify before handing over

1. `sh -n` every script, and `shellcheck` if it is installed.
2. Walk the pipeline skill's §4 table over the pipeline and each adapter. Fix every violation.
3. Run the workflow against a throwaway project before real work. Stub the slow or external steps (merge, CI, the agent) with something you can trigger by hand, such as a fake adapter earlier on `PATH`. Then do the pipeline skill's §5: relaunch after each side effect, and retry after a failure.
4. If you could not run something, for example because a tool is not installed here, say exactly what was not run, and give the user the commands to run it.

Then hand over: what the workflow does in two sentences, the decisions you made on their behalf (capacities, the merge path, the review rounds), the repository settings to change, and the first commands to run (`siki project init`, `siki project apply plan.yaml --dry-run`, `siki project run`). Writing the real plan is the plan skill's job.
