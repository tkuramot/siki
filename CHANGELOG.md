# Changelog

Changes that matter to people using siki, in the [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. Breaks of the [compatibility rules](docs/design.md#111-compatibility-rules) are under **Breaking**.

## [Unreleased]

### Changed

- `siki project run` and a waiting `siki resource acquire` read only the events appended since their last read, instead of the whole log every second, so a long log no longer slows them.

## [0.2.0]

### Added

- A task's `priority` in the plan, `normal` (the default) or `high`, and a resource's `reserved` units in `siki.yaml`. `high` tasks are granted resources first and may take reserved units, so urgent work added while a resource is full need not wait for a holder to release. `--json` shows `priority` on tasks and `reserved` on resources, and apply reports `priority` in `fields`.

### Changed

- The event log format is now 2. Once this siki appends to a project, an older siki refuses its log; upgrade every `siki` on `PATH`.
- Resources are granted in the order tasks asked for them, not in plan order. Reordering a plan is no longer a change: `siki project apply` no longer reports `order` in `fields`, and a plan that only moves tasks applies nothing.

## [0.1.0]

The first release.
