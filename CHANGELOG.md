# Changelog

## v0.2.0 (2026-12-29)

- Installing checks for a working Git and a real project folder first, and says what to do if something is missing.
- `guardrope demo` shows a blocked step and a rewind in a temporary folder.
- Changes to CI pipelines and lock files are no longer blocked. If you didn't mention them, Guardrope tells you at the end of the task.
- About a third less delay per edit in large repositories.
- Rewind brings back an edit of yours that the agent threw away, for example with `git checkout -- file`.
- Rewind no longer undoes your own edit when you reject the agent's edit and make it yourself, when your change makes the agent's edit fail, or when you edit a file while a slow command that names it is running.
- Slow computers get up to a second per snapshot instead of 0.3, so a rewind restores more there.
- The first snapshot of a project is no longer missed when the computer is busy.
- Notices failing tests when `| tail` cuts off the summary.
- Allows `git rm --cached .env`, which leaves the file itself alone.
- Stays quiet when the agent waits before each try, as in `sleep 30 && gh pr checks`.
- Stays quiet when you ask for a command to be repeated, for example to check a flaky test.
- `guardrope version` shows the right version after `go install`.
- Rewind also restores files that the agent changed with a long-running script, when the script clearly writes them.
- The rewind preview says when it also undoes work on your later messages.

## v0.1.0 (2026-12-24)

First release.

- Blocks blind retries and stuck loops in Claude Code, including failures hidden by a pipe.
- `guardrope rewind`: back to the last state where the tests passed, keeping your own edits. Undoable.
- `install` and `uninstall` leave your existing Claude Code settings as they were.
- Blocks unrequested changes to `.env`, keys, lock files, CI and Claude settings.
- Blocks weakening tests while they fail: skips, removed assertions, deleted test files.
- Snapshots older than a week are removed.
- Snapshots keep working after `git gc` in the project.
