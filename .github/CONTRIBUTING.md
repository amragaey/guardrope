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

## Everything else

```bash
go vet ./... && go test ./...
```

- Go standard library only. Hooks run on every tool call, so startup time counts.
- No network code, ever.
- Never weaken a test to make it pass.
- One change per pull request.
- Test in a throwaway project. `GUARDROPE_HOME=/some/tmp/folder` keeps your own data out of it.

The README graphics are built from `assets/src` with `./assets/src/render.sh`.
