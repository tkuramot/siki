---
tags: [workflow]
max_turns: 60
timeout_seconds: 1800
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

siki を会社のリポジトリで使いたい。うちは self-hosted GitLab (gitlab.example.co.jp) で、リポジトリは ~/src/billing、エージェントは Codex CLI (`codex`) を tmux の中で動かしてる。glab はログイン済み。MR は squash merge 必須で、ソースブランチは merge 時に自動削除される設定。人間のレビューは MR の Draft を外したら完了の合図にしたい。同時に動かすエージェントは2つまで、俺がレビューできる MR は同時に4つくらいが限界。GitLab の issue 1つを1タスクにして、依存してる issue は MR が出た時点で上に積んで始めてほしい。contrib の claude-tmux-github みたいな workflow を作って。
