# claude-tmux-github

The name lists the adapters the example uses. The workflow: this example runs one GitHub issue per task. Claude Code implements it in a tmux window, an independent Claude reviews the diff, and you review the draft PR before your teammates do. The PR merges automatically once approved, and dependent tasks can start on the draft PR before it merges.

It is a reference to copy and adapt, not a library (§10 D17 of the [design](../../../docs/design.md)).

## Flow

```mermaid
sequenceDiagram
    participant run as siki project run
    participant P as pipeline (issue-12)
    participant A as claude (tmux window)
    participant R as claude -p (reviewer)
    participant GH as GitHub
    actor H as you

    run->>P: start
    P->>P: acquire agents, create worktree
    P->>A: start with the issue
    A->>A: implement, commit
    A->>P: siki task set submitted=<sha>
    loop up to 3 rounds
        P->>R: git diff
        R-->>P: findings, VERDICT
        P->>A: findings (if CHANGES)
        A->>P: submitted=<new sha>
    end
    P->>P: release agents, acquire open-prs
    P->>GH: push, open draft PR
    P->>run: milestone ready
    run-->>run: start issue-13 on this branch
    H->>A: review the draft, ask for changes
    A->>GH: push
    H->>GH: Ready for review
    P->>GH: enable auto-merge (once the base is the default branch)
    GH->>GH: teammates approve, merge
    P->>P: close window, remove worktree
    P->>run: exit 0 (done)
    run-->>run: start issue-14
```

You act in two places only: the task's tmux window, to tell Claude what to change, and the PR on GitHub. Clicking **Ready for review** ends your review; the pipeline waits for it instead of a siki command, as it waits for the merge.

## What it shows

| siki feature | Where |
|---|---|
| Speculative start (§4.3) | `issue-13` starts on `issue-12`'s draft PR, at the `ready` milestone |
| Resources (§4.4) | `agents` is held while Claude implements; `open-prs` from the draft PR until the merge |
| Exit 0 only when final (§6.1) | The pipeline exits after the merge, which starts tasks waiting for `done` |
| Idempotent relaunch (§6.2) | The worktree, window, and PR are found and reused; `reviewed` skips a finished review, and lost findings are sent again |
| Attempt token (§6.1) | The window gets the token, so Claude can report; after a retry, the old window's writes are rejected and the window is replaced |

## Requirements

- `siki`, `git`, `bash`, `tmux` 3.0 or later, `jq`, `claude`, and `gh` logged in to the repository.
- A clone of the repository with `origin/HEAD` set. `git clone` sets it; otherwise run `git remote set-head origin --auto`.
- Repository settings on GitHub:
  - **Branch protection with required approvals** on the default branch. Without it, auto-merge merges the PR as soon as you click Ready for review.
  - **Allow merge commits** and **Allow auto-merge**.
  - **Require branches to be up to date before merging** turned off. Auto-merge does not update a branch, so a retargeted stacked PR would wait forever.
  - **Automatically delete head branches.** When a PR merges, GitHub then retargets the PRs stacked on it to the default branch. The example relies on merge commits for the same reason: a stacked branch needs no rebase after its dependency merges. A repository that requires squash merges needs a rebase step (`git rebase --onto`).
- Draft PRs, branch protection, and auto-merge are not available for private repositories on GitHub's free plan.

## Usage

1. Copy this directory next to a clone of the repository, and put the adapters on `PATH` for `siki project run`. Pipelines inherit its environment.

   ```sh
   cp -r contrib/examples/claude-tmux-github ~/work/myapp-siki
   export PATH="$PWD/contrib/adapters:$PATH"
   ```

2. In `siki.yaml`, set `name` and the capacities. In `plan.yaml`, list the issues: `repo` is the path of the clone, relative to `siki.yaml`, and `issue` is the issue number. Tasks may name different clones; the example's `docs-4` uses a second repository, so drop it if you use only one.

   ```yaml
   - id: issue-13
     deps:
       - {task_id: issue-12, milestone: ready}   # stacked on #12's draft PR
     vars: {repo: ../myapp, issue: "13"}
   ```

3. Start it:

   ```sh
   cd ~/work/myapp-siki
   siki project init
   siki project apply plan.yaml
   siki project run
   ```

4. Attach to the agents with `tmux attach -t siki-myapp`, or `tmux switch-client -t siki-myapp` from inside tmux. Each task has a window named after it. Claude starts in a new directory, so the first time it asks you to trust the folder, and it may ask for permission to run commands. It waits until you answer.

When a draft PR appears, it has passed the reviewer and is yours: review it, tell Claude in the task's window what to change, and click Ready for review when you are done. For teammates' review comments, tell Claude in the window to address them; it reads them with `gh`.

## Outputs

| Key | Written by | Meaning |
|---|---|---|
| `submitted` | Claude | The commit Claude asks to be checked. The pipeline waits until it equals `HEAD` with a clean tree |
| `reviewed` | pipeline | The commit whose review is over: it passed, or 3 rounds were spent on it |
| `ref` | pipeline | The branch; dependents start from it |

The PR is found by its branch on GitHub, so it is not recorded.

## Adapters

One adapter wraps one tool and acts on the current task, through `SIKI_PROJECT` and `SIKI_TASK`. The `siki-` prefix keeps them from shadowing `tmux`, `gh`, and `claude` on `PATH`. They are executables for pipelines to call, not siki subcommands.

| Adapter | Commands |
|---|---|
| `siki-worktree` | `ensure <base>`, `fetch`, `remove`; creates worktrees with `git-wt`, which copies the files listed in the clone's `.worktreeinclude`, such as `.env` |
| `siki-tmux` | `ensure <command>...`, `send <text>`, `exists`, `kill` |
| `siki-claude` | `start <prompt>`, `wait`, `review <prompt>` |
| `siki-gh` | `state <branch>`, `ensure-draft <branch> <base> <issue>`, `wait <pr> ready\|retargeted\|merged`, `auto-merge <pr>` |

## Known limits

- **Claude can still mark the PR ready.** The window denies `gh pr ready` and `gh pr merge`, but not `gh api`. This guards against a well-meant mistake, not misuse.
- **A retry does not return the PR to draft.** If the PR was already out of draft, the retried attempt skips your review.
- **A stacked task does not follow its dependency's later commits.** Fixes pushed to the dependency after `ready` reach the stacked PR only when the dependency merges. Rebasing on them is left out (M5 in §13 of the design).
- **A failed or closed dependency stalls its stacked PRs.** Their base is never retargeted, so they wait. Stop them by hand (§4.2).
- **Two unmerged dependencies in one repository** make the task fail, since it cannot pick a base.
- **The reviewer gives up after 3 rounds.** The last findings are left in `.git/worktrees/<name>/siki-review.md` of the clone for your review. A relaunch during the rounds starts counting again.
- **A failing reviewer fails the task.** An expired login or a rate limit on `claude -p` makes the task `failed`, rather than sending you empty findings. `siki task retry` resumes at the review.
- **Findings are typed into the window with `tmux send-keys`.** If you are typing in the window at that moment, the input mixes.
