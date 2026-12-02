# quickstart

Three tickets, with `sleep` standing in for the agent and the review, so it needs nothing but `siki`, `sh`, and `jq`. It shows siki itself: a task starting on another's unmerged PR, resources capping each step, and pipelines that continue after a restart or a retry. The run takes about 30 seconds.

Unlike the other examples, it uses no adapters, so its name does not list them (§13 of the [design](../../../docs/design.md)).

## Files

| File | What it is |
|---|---|
| [`siki.yaml`](siki.yaml) | The project: one milestone, `ready`, and two resources. Two agents may implement at once, but only one PR may wait for review |
| [`plan.yaml`](plan.yaml) | Three tasks. `add-orders-api` starts as soon as `add-orders-table`'s PR is open; `backfill-orders` waits for the table to merge |
| [`pipeline`](pipeline) | Run once per task attempt. It implements while holding `agents`, then opens a PR while holding `open-prs`, reports `ready`, and waits for review. `sleep 10` is the agent and `sleep 5` the review |

## Run it

Use the example from the release of siki you [installed](../../../README.md#install), so that the two agree:

```sh
git clone https://github.com/tkuramot/siki
cd siki
git checkout "$(siki --version | cut -d' ' -f3)"   # skip for a siki built from main
cd contrib/examples/quickstart
siki project init                   # registers this directory as the project quickstart
siki project load                   # makes the milestone and resources of siki.yaml those in effect
siki project apply plan.yaml
siki project run                    # stays in the foreground and prints nothing
```

Watch from another terminal, in the same directory. Everything run decides is in the event log (hashes shortened, comments added):

```console
$ siki event list --follow --type task.started --type milestone.reached --type task.done
2  2026-12-02 03:18:37  task.started  add-orders-table  (attempt 1)  {"token_hash":"7636d75d…"}
10  2026-12-02 03:18:50  milestone.reached  add-orders-table  (attempt 1)  {"milestone":"ready"}
11  2026-12-02 03:18:50  task.started  add-orders-api  (attempt 1)  {"token_hash":"8e758be4…"}   # the table's PR is open; no merge needed
14  2026-12-02 03:18:55  task.done  add-orders-table  (attempt 1)
15  2026-12-02 03:18:55  task.started  backfill-orders  (attempt 1)  {"token_hash":"baf5e794…"}  # the table merged
23  2026-12-02 03:19:03  milestone.reached  add-orders-api  (attempt 1)  {"milestone":"ready"}
27  2026-12-02 03:19:08  task.done  add-orders-api  (attempt 1)
30  2026-12-02 03:19:08  milestone.reached  backfill-orders  (attempt 1)  {"milestone":"ready"}   # waited for open-prs until the API merged
31  2026-12-02 03:19:13  task.done  backfill-orders  (attempt 1)
```

Meanwhile, `siki project show` shows what each task waits for, and `siki event list` without `--type` shows every resource request and grant too. Once all three are done, press Ctrl-C in both terminals and read the results:

```sh
siki task show add-orders-api                   # deps, milestones, resources, outputs, log path
siki task show add-orders-api --json            # the same task as JSON, for scripts
cat "$(siki task show add-orders-api --json | jq -r .pipeline_log)"   # what the pipeline printed
```

## Restart run

Tasks run for hours or days in real use, so run must survive being stopped. Start over (see [Clean up](#clean-up)), run again, and press Ctrl-C after about 12 seconds, once `add-orders-table` has implemented:

```console
$ siki project show
TASK              STATE    MILESTONES  WAITING FOR
add-orders-table  active   -
add-orders-api    pending  -           waits for add-orders-table to reach ready
backfill-orders   pending  -           waits for add-orders-table to be done
$ siki task show add-orders-table
...
resources:
  held open-prs since 2026-12-02 03:21:19
outputs:
  implemented=yes
```

Stopping run killed the pipeline, but the task stayed `active` and kept its resources. Start `siki project run` again. The log gets `task.relaunched`, not a new `task.started`: the same attempt continues. The pipeline finds `implemented=yes` and goes straight to the PR, so `implementing: Add the orders table` appears once in its log. Outputs are how a pipeline knows what is already done; a real one also checks the world, such as whether the PR exists, before acting again.

## Fail and retry

While `add-orders-table` is in review, kill its pipeline, as you would to stop a task by hand:

```console
$ siki task show add-orders-table | grep pid
pid:        37844
$ kill 37844
$ siki project show
TASK              STATE    MILESTONES  WAITING FOR
add-orders-table  failed   ready
add-orders-api    active   -
backfill-orders   pending  -           waits for add-orders-table to be done
```

`add-orders-api`, which already started on the `ready` milestone, keeps running; `backfill-orders` waits for the table to be `done`, which a failed task never is. siki does not retry on its own. Retry it:

```sh
siki task retry add-orders-table
```

Attempt 2 starts with a new attempt token, no resources, and no milestones, but with the outputs of attempt 1. So it skips implementing, reaches `ready` again, and finishes; `backfill-orders` then starts. Any process left from attempt 1 that calls `siki task set` is now rejected, since its token is stale.

## Clean up

The state lives outside this directory. To start over, stop run and delete it:

```sh
rm -rf "${XDG_STATE_HOME:-$HOME/.local/state}/siki/quickstart"
siki project init
siki project load
siki project apply plan.yaml
```

## Next

- [`claude-tmux-github`](../claude-tmux-github) is the same shape with real tools: Claude Code implements in a tmux window, and the pipeline opens the PR on GitHub, relays your reviews, and merges.
- [§6 of the design](../../../docs/design.md#6-pipelines) is the full contract a pipeline must keep.
