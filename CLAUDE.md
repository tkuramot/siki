# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Status

siki is a Go CLI scheduler, specified in `docs/design.md` and implemented in `cmd/siki` and `internal/`. The design is the source of truth: read the relevant sections before writing code, cite them (`§4.4`, `D20`) when a reason lives there, and update the design in the same change if the code must diverge. A change must keep the guarantees in §9 or say which one it gives up.

## Commands

```sh
go build ./...
go test ./...
go test -race ./...                          # required for runloop, lock, and event appends
go test ./internal/core -run TestName -v     # single test
go vet ./...
gofmt -l .                                   # must print nothing
```

## Architecture

Layout follows §13. The rules that span packages:

- **The board is a replay of `events.jsonl`** (§2). `internal/core` holds two pure functions: Reduce (events → board) and Decide (board → decision events). Keep them free of I/O, clocks, randomness, and goroutines; inject time and the attempt token from `internal/runloop`. Most logic and most tests belong here.
- **Facts vs. decisions.** Any command may append facts; only `siki project run` appends decisions (§5.3). Write commands validate against the board *while holding the append lock*, then append (§5.2). Never validate outside the lock.
- **Attempt token** fences stale writers (§6.1, D20). No command, `--json` included, may print it.
- **Unix only** (macOS, Linux; §1.2). Windows is not supported, so don't add Windows code paths.
- **OS-specific code** (file locks, process group at spawn) stays in `internal/lock` and the spawn site, behind `//go:build unix`. Depend only on what D18 allows: spawn in a new group, wait, kill, file locks.
- **Public contracts** (§11.1): the `--json` output (D14), the event envelope, and `siki.yaml`. Output without `--json` is for people and may change. Fields are only added; readers tolerate unknown states and event types. JSON keys are snake_case; references to a task are `task_id` (D14).
- **Strict input.** `siki.yaml` rejects unknown keys; names and keys are validated against the patterns in §4 and §8.

## Go conventions

Write the simplest code that satisfies the design. Specifically:

- **Dependencies:** stdlib, a YAML parser, and `urfave/cli/v3` (D15); file locks use `flock(2)` from `syscall`. Ask before adding anything else, including test helpers.
- **Packages** are named for what they provide (`event`, `plan`), never `util`, `common`, or `types`. Keep everything under `internal/`.
- **Interfaces** are declared by the consumer and only when there are two implementations or a test needs a fake. Return concrete types.
- **Errors:** wrap with `fmt.Errorf("...: %w", err)` adding context the caller lacks; compare with `errors.Is` / `errors.As`. No panics for expected failures. A rejected write names the task and its current attempt (§6.1).
- **Concurrency:** blocking operations (`acquire`, the runloop, waiting on children) take a `context.Context` as the first parameter. Every goroutine has an owner that waits for it to exit.
- **No package-level mutable state.** Pass the project, paths, and clock explicitly. The one exception is `version` in `cmd/siki`, which release builds set with `-ldflags -X`.
- **Vocabulary:** use the terms in §2 exactly (task, attempt, milestone, resource, pipeline, run, history) in identifiers, messages, and comments. Don't introduce synonyms such as job, step, or lock for resource.
- **Tests:** table-driven, stdlib `testing` only, `t.TempDir()` for state directories. Guarantee tests (§9) drive the core with event sequences; process tests use a dummy pipeline script, never tmux, git, or gh.

## Comments

- Doc comments on exported identifiers and on each package, starting with the identifier's name.
- Inside functions, comment only *why*: an invariant, a race being avoided, or a design reference. Don't restate what the code says, narrate changes, or leave commented-out code.
- One line is usually enough. If an explanation needs a paragraph, it likely belongs in `docs/design.md`.

## Commits

- One commit per logical change: a feature, a fix, or a refactor. Don't mix a refactor or formatting change with a behavior change.
- Each commit builds and passes `go test ./...` on its own.
- A code change that diverges from `docs/design.md` updates the design in the same commit.
- A change people using siki would notice (the CLI, `siki.yaml`, the `--json` output, the event log, `contrib/`, the plugin) adds a line to `## [Unreleased]` in `CHANGELOG.md` in the same commit. A break of a §11.1 rule goes under `### Breaking`, with how to migrate.
- Message: imperative subject line (e.g. `Add Reduce for task events`), body only when the *why* isn't obvious.
