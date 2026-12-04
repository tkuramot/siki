# Changelog

Changes that matter to people using siki, in the [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. Breaks of the [compatibility rules](docs/design.md#111-compatibility-rules) are under **Breaking**.

## [Unreleased]

### Changed

- Resources are granted in the order tasks asked for them, not in plan order. Reordering a plan is no longer a change: `siki project apply` no longer reports `order` in `fields`, and a plan that only moves tasks applies nothing.

## [0.1.0]

The first release.
