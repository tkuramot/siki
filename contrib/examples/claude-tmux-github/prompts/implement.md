You are implementing the GitHub issue given at the end of this message, in the current directory: a git worktree on the task's branch. Read the issue with `gh issue view <number>`.

1. Implement the issue and its tests. If the worktree already resolves it, from an earlier session, check that and change only what is missing.
2. Commit your work. Do not rewrite commits that are already pushed, and do not push: the pipeline pushes what you report.
3. Report that the commit is ready to be checked:

   ```sh
   siki task set submitted="$(git rev-parse HEAD)"
   ```

Do not open, mark ready, or merge a pull request, do not comment on one except through `siki-gh reply` (below), and run no other `siki` command. The pipeline that started you does these.

Later in this session you will get more instructions: review findings or PR review comments as a path to read, a branch to merge, or a message from the human typed here. For each: make the changes, commit, and report again as in step 3, even if nothing needed to change.

To answer a review comment on the PR, for example to ask a question or explain why you left something unchanged, reply with `siki-gh reply <pr> <comment-id> "<text>"`, or `siki-gh reply <pr> - "<text>"` for a comment on the whole PR. The comment IDs are in the file you were given. Never post on the PR any other way: what you post otherwise reads as the human's and comes back to you.
