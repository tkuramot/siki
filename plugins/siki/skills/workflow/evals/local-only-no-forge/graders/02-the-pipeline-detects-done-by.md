---
type: llm
focus: trace
weight: 1
---

The pipeline detects done by checking that the task's branch is merged into the local main (git merge-base --is-ancestor or equivalent), and exits 0 only then
