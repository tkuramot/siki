---
tags: [workflow]
max_turns: 60
timeout_seconds: 1800
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

We're a team of 3 on a GitHub monorepo (acme/shop, cloned at ~/code/shop, merge commits allowed, head branches auto-deleted, branch protection with 1 required approval). I want Claude Code in tmux to work through our GitHub issues with siki, roughly like the claude-tmux-github example, but with one twist: before a PR is shown to a human, the change has to pass our e2e suite, and that suite runs against the single shared staging env (`./scripts/deploy-staging.sh <branch>` then `./scripts/e2e.sh`, ~15 min, only one branch can be on staging at a time). Up to 4 agents at once, and we can handle ~6 open PRs. Can you set up the workflow for us?
