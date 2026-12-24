# Changelog

## Unreleased

- About a third less delay per edit in large repositories.
- Notices failing tests when `| tail` cuts off the summary.
- Stays quiet when you ask for a command to be repeated, for example to check a flaky test.
- `guardrope version` shows the right version after `go install`.

## v0.1.0 (2026-12-24)

First release.

- Blocks blind retries and stuck loops in Claude Code, including failures hidden by a pipe.
- `guardrope rewind`: back to the last state where the tests passed, keeping your own edits. Undoable.
- `install` and `uninstall` leave your existing Claude Code settings as they were.
- Blocks unrequested changes to `.env`, keys, lock files, CI and Claude settings.
- Blocks weakening tests while they fail: skips, removed assertions, deleted test files.
- Snapshots older than a week are removed.
- Snapshots keep working after `git gc` in the project.
