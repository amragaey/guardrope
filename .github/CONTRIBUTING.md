# Contributing

Thanks for helping. What matters here, in order: few false alarms, never lose work, invisible until needed, private.

## Reporting a false alarm

This is the most useful thing you can send. Open an issue with the output of `guardrope report` and what the agent was doing. Remove anything private first.

## Changing what trips

Every change to a detector or threshold needs two tests that send real hook events to the real program: one that should trip, and a similar one that must not. If you can't write the second one, the signal is probably too vague.

## Changing Rewind

Anything touching `internal/snap` or `internal/rewind` must pass the random runs at a higher count:

```bash
GUARDROPE_RANDOM_RUNS=250 go test ./test/ -run Random -count=1
```

If the README's numbers could change, rerun [the benchmark](../benchmarks/README.md) too.

## Send a change

1. Every change starts from an [issue](https://github.com/amragaey/guardrope/issues). Open one if there is none, and comment on it before starting anything large.
2. Branch from `main`, for example `fix/slow-rewind`.
3. Run the checks. The second one builds a release and uses it like a new user, in a temporary home folder:

   ```bash
   gofmt -l cmd internal test && go vet ./... && go test ./...
   sh test/install.sh
   ```

4. Open a pull request with "Fixes #123" in the description. The `linux` and `mac` checks must pass. It is then squashed into one commit, with the pull request's title as the message.

## Rules for code

- Go standard library only. Hooks run on every tool call, so startup time counts.
- No network code, ever.
- Never weaken a test to make it pass.
- One change per pull request.
- Test in a throwaway project. `GUARDROPE_HOME=/some/tmp/folder` keeps your own data out of it.

The README graphics are built from `assets/src` with `./assets/src/render.sh`.

## Release

For maintainers. In a pull request, rename "Unreleased" in `CHANGELOG.md` to the version and date. After merging it, tag that commit on `main`:

```bash
git tag v0.2.0 && git push origin v0.2.0
```

CI runs every check again, builds each system's program with checksums, and creates the GitHub release.
