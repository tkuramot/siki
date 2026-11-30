---
tags: [workflow]
max_turns: 60
timeout_seconds: 1800
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit, Bash]
---

個人開発のリポジトリ (~/hobby/synth、remote なし、main ブランチのみ) で siki を使いたい。タスクは自分で書いた TODO.md の項目で、GitHub も PR も使わない。Claude Code に tmux で実装させて、別の Claude にレビューさせたあと、自分で `git diff main...<branch>` を見て、良ければ自分で main に merge する。merge したら後続のタスクが始まってほしいけど、レビュー済みの段階でその上に積んで始められるならそれも欲しい。マシンが非力なのでエージェントは同時に1つだけ。こういう workflow 作れる？
