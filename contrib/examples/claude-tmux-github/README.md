# claude-tmux-github

The name lists the adapters the example uses. The workflow: this example runs one GitHub issue per task through three reviews. Claude Code implements it in a tmux window, and an independent Claude reviews the diff. Then you review the draft PR, and your teammates review it after you. The pipeline merges the PR once a teammate approves it. Dependent tasks can start before the merge, on the draft PR or once you have reviewed it.

It is a reference to copy and adapt, not a library (§10 D17 of the [design](../../../docs/design.md)).

## Flow

### Across tasks

`myapp-13` depends on `{task_id: myapp-12, milestone: drafted}`, so it starts on #12's draft PR, long before #12 merges. The pipelines learn what happens on GitHub by polling it. siki starts the pipelines and records what they and Claude report; it never contacts GitHub.

```mermaid
sequenceDiagram
    participant run as siki project run
    participant P12 as pipeline myapp-12
    participant P13 as pipeline myapp-13
    participant GH as GitHub
    actor H as you
    actor T as teammates

    run->>P12: start: no dependencies
    Note over run,P13: myapp-13 is pending: it waits for myapp-12 to reach drafted
    Note over P12: gate 1: Claude implements, an independent Claude reviews
    P12->>GH: push, open draft PR #12
    P12->>run: siki task set ref=… then siki task milestone drafted
    run->>P13: start: myapp-12 reached drafted
    Note over P13: branches from myapp-12's ref, gate 1
    P13->>GH: open draft PR #13 with base siki/myapp/myapp-12

    H->>GH: review #12 (comments)
    loop every 60 s
        P12->>GH: poll #12: new reviews of yours? out of draft? approved?
    end
    Note over P12: Claude fixes #12, the pipeline pushes
    P13->>GH: fetch: #12's branch has new commits
    Note over P13: Claude merges them into #13, the pipeline pushes

    H->>GH: Ready for review on #12
    P12->>run: siki task milestone self-reviewed
    T->>GH: approve #12
    P12->>GH: merge #12 (approved at its head, base is main)
    GH->>GH: delete #12's branch, retarget #13 to main
    P12->>run: next poll sees MERGED, exit 0: myapp-12 is done
    Note over run: tasks waiting for done of myapp-12 start
    Note over P13: #13 goes through your review and your teammates' the same way
```

### One task

A task passes three gates. Each gate is a loop of feedback and fixes, and passing it is a milestone or the merge. Claude never pushes; it commits and reports with `siki task set submitted=<sha>`, and the pipeline pushes.

```mermaid
stateDiagram-v2
    direction TB
    [*] --> gate1: run starts the task, which acquires in-flight
    gate1: gate 1, independent Claude (draft PR not open yet)
    gate1 --> gate1: findings, up to 3 rounds, then Claude fixes
    gate1 --> gate2: PASS or 3 rounds. Releases in-flight, acquires open-prs, opens a draft PR, milestone drafted
    gate2: gate 2, you (PR is a draft)
    gate2 --> gate2: your review or new dependency commits, then Claude fixes
    gate2 --> gate3: Ready for review, milestone self-reviewed
    gate3: gate 3, teammates (PR is ready)
    gate3 --> gate3: your review or new dependency commits, then Claude fixes
    gate3 --> [*]: approved at its head, base is the default branch. Pipeline merges and exits 0, task done
    gate2 --> [*]: PR closed without merging, task failed
    gate3 --> [*]: PR closed without merging, task failed
```

### What your actions do

You act in two places only: on the PR on GitHub, and, if you like, in the task's tmux window. In gate 1 the pipeline checks Claude's report every 10 seconds; from the draft PR on, it checks the PR and Claude together every minute. `POLL_SECONDS` overrides both.

| You do | The pipeline | siki |
|---|---|---|
| Submit a review on the PR: comments on lines, or a reply in a thread | Writes the review to a file and tells Claude to address it. Pushes Claude's commit once Claude reports | `sent_review`, `waiting_on=claude`, then back to `you` or `team` |
| Type into the task's window | Nothing until Claude reports, then pushes | none |
| Commit on the PR's branch, say a suggestion on GitHub | Tells Claude to merge it, then pushes | `waiting_on=claude` |
| Click **Ready for review** | Ends your review, but only once Claude is idle and its fixes are pushed | milestone `self-reviewed`: tasks waiting for it start. `waiting_on=team` |
| (Teammate) approve | Merges, if the approval is of the head commit, that commit is everything Claude reported, nobody requests changes, and the base is the default branch | the exit makes the task `done`: tasks waiting for `done` start |
| (Teammate) request changes or comment | Nothing: relay what should change as a review of yours, or in the window | `waiting_on=team`, or `you` while the PR is a draft |
| Close the PR without merging | Fails the task. `siki task retry` then opens a new draft PR | `failed` |

Claude answers your comments in their threads, with `siki-gh reply`. Its replies start with `[from Claude]`, which keeps them from being relayed back to it.

## What it shows

| siki feature | Where |
|---|---|
| Speculative start (§4.3) | Two milestones to start on: `myapp-13` starts at `drafted`, the earliest point; `myapp-docs-4` starts at `self-reviewed`, after you accepted #12's design |
| Following a provisional result (§4.3) | A stacked task merges its dependency's new commits whenever its Claude is idle |
| Resources (§4.4) | `in-flight` bounds implementations, until the independent review passes; `open-prs` bounds PRs, from the draft until the merge |
| Exit 0 only when final (§6.1) | The pipeline merges and exits, which starts tasks waiting for `done` |
| Outputs as progress (§4.2, §4.5) | `waiting_on` says whose turn it is, which milestones cannot: they are never taken back |
| Idempotent relaunch (§6.2) | The worktree, window, and PR are found and reused; `reviewed` skips a finished review, `sent_review` a relayed one, and an instruction lost with the pipeline is sent again |
| Attempt token (§6.1) | The window gets the token, so Claude can report; after a retry, the old window's writes are rejected and the window is replaced |

## Requirements

- `siki`, `git`, `bash`, `tmux` 3.0 or later, `jq`, `claude`, and `gh` 2.48 or later, logged in to the repository. You and the pipelines use the same GitHub account, which authors the PRs.
- A clone of the repository with `origin/HEAD` set. `git clone` sets it; otherwise run `git remote set-head origin --auto`.
- Repository settings on GitHub:
  - **Allow merge commits.** A stacked branch then needs no rebase, neither when it follows its dependency nor after the dependency merges. A repository that requires squash merges needs a rebase step (`git rebase --onto`).
  - **Automatically delete head branches.** When a PR merges, GitHub then retargets the PRs stacked on it to the default branch.
  - **Required status checks**, in branch protection or a ruleset on the default branch, if CI must pass before the merge. Without them the pipeline merges on approval alone. A refused merge is tried again every minute.
  - **Require branches to be up to date before merging** turned off. A retargeted stacked PR is behind the default branch by its dependency's merge commit, and the pipeline does not update it.
- Draft PRs are not available for private repositories on GitHub's free plan.

## Usage

1. Copy this directory next to a clone of the repository, and put the adapters on `PATH` for `siki project run`. Pipelines inherit its environment.

   ```sh
   cp -r contrib/examples/claude-tmux-github ~/work/myapp-siki
   export PATH="$PWD/contrib/adapters:$PATH"
   ```

2. In `siki.yaml`, set `name` and the capacities. In `plan.yaml`, list the issues as tasks named `<repository>-<issue>`: `repo` is the path of the clone, relative to `siki.yaml`, and `issue` is the issue number. Tasks may name different clones; the example's `myapp-docs-4` uses a second repository, so drop it if you use only one.

   ```yaml
   - id: myapp-13
     deps:
       - {task_id: myapp-12, milestone: drafted}   # stacked on #12's draft PR
     vars: {repo: ../myapp, issue: "13"}
   ```

3. Optionally, list in `.worktreeinclude` at the top of the clone the gitignored files a worktree needs, such as `.env`, in `.gitignore` syntax. They are copied into each new worktree.

4. Start it:

   ```sh
   cd ~/work/myapp-siki
   siki project init
   siki project load
   siki project apply plan.yaml
   siki project run
   ```

5. See whose turn each task is with `siki task show <task>` (`waiting_on`). Attach to the agents with `tmux attach -t siki-myapp`, or `tmux switch-client -t siki-myapp` from inside tmux. Each task has a window named after it. Claude starts in a new directory, so the first time it asks you to trust the folder, and it may ask for permission to run commands. It waits until you answer.

When a draft PR appears, it has passed the independent reviewer and is yours: review it on GitHub and submit your comments as a review. Click Ready for review when you are done. For teammates' comments, write what should change as a review of your own, or tell Claude in the window.

## Outputs

| Key | Written by | Meaning |
|---|---|---|
| `submitted` | Claude | The commit Claude asks to be checked. Claude is idle while it equals `HEAD` with a clean tree; the pipeline clears it when it gives Claude an instruction |
| `reviewed` | pipeline | The commit whose independent review is over: it passed, or 3 rounds were spent on it |
| `ref` | pipeline | The branch; dependents start from it |
| `sent_review` | pipeline | The ID of the newest review of yours that was sent to Claude. Later ones are new |
| `waiting_on` | pipeline | Whose turn it is: `claude`, `you`, `team`, `dependency` (approved, but a stacked PR merges only after its dependency), or `blocked` (approved, but GitHub refuses the merge, say for failing checks; see the pipeline's log) |

The PR is found by its branch on GitHub, so it is not recorded.

## Adapters

One adapter wraps one tool and acts on the current task, through `SIKI_PROJECT` and `SIKI_TASK`. The `siki-` prefix keeps them from shadowing `tmux`, `gh`, and `claude` on `PATH`. They are executables for pipelines to call, not siki subcommands.

| Adapter | Commands |
|---|---|
| `siki-worktree` | `ensure <base>`, `fetch`, `remove` |
| `siki-tmux` | `ensure <command>...`, `send <text>`, `exists`, `kill` |
| `siki-claude` | `start <prompt>`, `idle`, `wait`, `review <prompt>` |
| `siki-gh` | `state <branch>`, `ensure-draft <branch> <base> <issue>`, `status <pr>`, `reviews <pr> <after> <file>`, `reply <pr> <comment> <text>`, `merge <pr> <sha>` |

`git-wt`, which `siki-worktree` uses, is a git extension rather than an adapter: it knows nothing of siki. It creates a worktree and copies into it the gitignored files listed in `.worktreeinclude`. It is copied from [tkuramot/dotfiles](https://github.com/tkuramot/dotfiles/blob/main/scripts/git-wt).

## Known limits

- **Claude can still post on the PR without the marker.** The window denies `gh pr comment` and `gh pr review`, but not `gh api`. A review posted that way reads as yours and comes back to Claude. This guards against a well-meant mistake, not misuse.
- **Only submitted reviews are relayed.** A comment in the PR's Conversation tab is not a review; comment on the changed files, or reply in a review thread. While you have a review pending, later reviews wait for it, and Claude's replies may be refused, since GitHub allows one pending review per account and PR and Claude posts as you.
- **Closing the task's window fails the task** once Claude is needed again. `siki task retry` opens a new window, where a new Claude session starts from the worktree.
- **An instruction may reach Claude twice.** A relaunch resends the last instruction if Claude has not reported since, in case it was lost.
- **Teammates' comments are not relayed.** On a public repository anyone can comment, so relaying them would let anyone instruct Claude. You decide what to pass on.
- **Any new commit needs a new approval**, since the pipeline merges only the approved head commit. That includes merges of the dependency's new commits.
- **Fixes after the draft PR are not bounded by `in-flight`.** The task holds `open-prs` by then, and acquiring `in-flight` again would break the declaration order (§4.4). Many tasks may therefore be fixing at once.
- **A stacked task follows its dependency only after its own draft PR is open**, and only while its Claude is idle. Commits the dependency gets earlier are merged then. Claude resolves conflicts in the merge.
- **A retry does not return the PR to draft.** If the PR was already out of draft, the retried attempt skips your review.
- **A failed or closed dependency stalls its stacked PRs.** Their base is never retargeted, so they wait. Stop them by hand (§4.2).
- **Two unmerged dependencies in one repository** make the task fail, since it cannot pick a base.
- **The independent reviewer gives up after 3 rounds.** The last findings are left in `.git/worktrees/<name>/siki-review.md` of the clone for your review. A relaunch during the rounds starts counting again.
- **A failing reviewer fails the task.** An expired login or a rate limit on `claude -p` makes the task `failed`, rather than sending you empty findings. `siki task retry` resumes at the review.
- **Instructions are typed into the window with `tmux send-keys`.** If you are typing in the window at that moment, the input mixes.
