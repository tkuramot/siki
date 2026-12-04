---
name: plan
description: Write, revise, and apply a siki plan (plan.yaml) — the tasks, their dependencies and milestone edges, and their vars. Use this whenever the user wants to turn tickets, issues, or a feature into siki tasks, add or drop tasks, change dependencies, apply a plan with `siki project apply`, or replan a running siki project (for example after a task merged), even if they only say "split this up for siki" or "update the plan".
---

# Planning a siki project

A plan is the list of tasks siki schedules. Each task is one run of the project's pipeline. siki starts each task the moment its dependencies allow, so every edge costs parallelism, and every missing one can cost rework. The format and the apply flags are in `siki project apply --help`, and siki's errors say how to fix themselves. This skill covers what the CLI cannot tell you: whether the plan will do anything useful.

The authoritative rules are §4 of siki's design, `${CLAUDE_PLUGIN_ROOT}/docs/design.md` (§4.1 plan, §4.3 dependencies and milestones, §4.6 applying). When a case here does not settle a question, read only that chapter: `sed -n '/^## 4\./,/^## 5\./p' "${CLAUDE_PLUGIN_ROOT}/docs/design.md"`.

## Read the pipeline before writing the plan

siki accepts plans that cannot work, because the other half of the contract lives in the project's pipeline, which siki does not inspect:

- **Var keys are free-form.** A key the pipeline never reads is silently ignored, and one it needs but you leave out fails the task at runtime. Take the keys from the pipeline (`grep -n 'vars\.' <pipeline>`), not from what seems natural.
- **A milestone edge helps only if the pipeline builds on the dependency.** Find how the pipeline picks its starting point. If it always branches from the default branch, and never reads a dependency's output such as `ref` or `branch`, a dependent that starts on `ready` does not have the dependency's code. In that case, say so, and either use `done` edges for tasks that need each other's code or propose the pipeline change. Don't plan a stack the pipeline cannot build.
- **The pipeline may refuse some shapes.** Many refuse two unfinished dependencies in the same repo, because there is no single base to start from (§10 D4). Check for such a rule and plan around it.

Read the declarations in effect too, with `siki project show --json`: `milestones` (the only names an edge may use) and `limits.speculation_depth` (default 1). They are those of `siki.yaml` as last loaded (§10 D22); if the human has edited `siki.yaml` since, `siki project show` warns, and they must run `siki project load` before a plan can use the new milestones.

## Choose each edge

For each pair of tasks, ask what the later one needs from the earlier one:

| Edge | Use when |
|---|---|
| none | It needs nothing the other produces. Touching the same files is not enough on its own: such conflicts are resolved at rebase (§10 D5) |
| milestone, e.g. `{task_id: x, milestone: ready}` | It can build on x's provisional result, x's interface is unlikely to change in review, and the pipeline builds on dependencies (above) |
| done, a bare `x` | It needs x's final result: x is risky or likely to change in review, or the pipeline cannot build on an unmerged result |

When unsure between none and an edge, add the edge. A spurious edge costs latency that `siki project show` shows. A missing one surfaces later as a broken PR.

What milestone edges do that a planner does not expect:

- **Depth.** A milestone edge is honored only while the chain of unfinished tasks behind it is no deeper than `limits.speculation_depth`. With the default of 1, a task that waits for `ready` of a task that itself started on `ready` waits for `done` instead. A deep stack does not run as a stack, so don't promise one.
- **Per attempt.** If x is retried, its milestones are cleared, and dependents that have not started wait for the new attempt.

## Shape the tasks

- One task is one pipeline run, usually ending in one reviewable result such as a PR. Cut along those lines, not along files or layers.
- Plan order does not matter: tasks start when their dependencies allow, and resources go to whoever asked first. What must run first is an edge.
- `priority: high` marks urgent work, such as a hotfix added while a resource is full: its requests go first and may take the units a resource reserves (§4.4). It is the human's call, so set it only when they ask.
- The plan cannot mention resources. To keep two tasks from running at the same time, add an edge.
- **Don't reuse an ID.** A task dropped from the plan after it started is kept as history, and listing its ID again revives that old task, `done` state and all. Check `siki project show --json | jq -r '.tasks[].id'` before naming new tasks. If an ID is taken, pick another one. Don't reach for `--allow-restore`.

## Apply only with the human's agreement

Validate with `siki project apply <file> --dry-run`, show the human the diff, and apply only once they agree. siki keeps no approval state (§10 D9). Whoever runs `apply` is the approval, so applying on your own means nobody approved. Treat `--allow-remove` the same way: it drops unfinished work, so it is the human's call, not a way to silence an error.

## Revising a running plan

Several pipelines may replan at once, and the plan file on disk may be stale. Start from the board, and never apply without `--base-seq`:

```sh
board=$(siki project show --json)    # one read, so seq and the plan match
seq=$(printf '%s\n' "$board" | jq -er .plan_seq)
printf '%s\n' "$board" | jq '{tasks: [.tasks[] | select(.in_plan) | {id, title, priority, deps, vars}]}' > plan.yaml
```

To show the human the diff before applying, run `siki project apply plan.yaml --base-seq "$seq" --dry-run --json`; then apply with `--base-seq` set to its `base_seq`, so the plan applied is the one the human approved. The applied `--json` output's `plan_seq` is the `--base-seq` of a further revision.

If the apply is rejected because the plan changed since `--base-seq`, export again and redo the edits.

What a revision does to tasks that already started:

- New `vars` take effect at once. A running pipeline sees them only if it reads them again, so check whether it does, and say so.
- New `deps` gate only future starts: a `pending` task at once, an `active` or `failed` task from its next attempt, a `done` task never.

**After a task merges**, compare what it actually did (`siki task show <id>`, its diff) with what the plan predicted:

- Is a pending dependent now duplicated or invalidated?
- Does a dependent need a different var, such as a new ticket?
- Did the work reveal a dependency nobody planned for?

Keep the edits minimal, and say why each one is needed.
