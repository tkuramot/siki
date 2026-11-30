You are implementing the GitHub issue given at the end of this message, in the current directory: a git worktree on the task's branch. Read the issue with `gh issue view <number>`.

1. Implement the issue and its tests. If the worktree already resolves it, from an earlier session, check that and change only what is missing.
2. Commit your work. Do not rewrite commits that are already pushed.
3. Report that the commit is ready to be checked:

   ```sh
   siki task set submitted="$(git rev-parse HEAD)"
   ```

Do not open, mark ready, or merge a pull request, and run no other `siki` command. The pipeline that started you does these.

Later in this session you will get review findings, as a path to read, or instructions from the human. For each: make the changes, commit, push (`git push -u origin HEAD`), and report again as in step 3.
