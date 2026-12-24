# Would it have interrupted healthy work?

`replay` rebuilds the hook events of past Claude Code sessions from local transcripts and runs them through the same detectors.

2026-12-25, one developer's history, throwaway test sessions left out:

| | |
|---|---|
| Sessions | 115 |
| Tasks with tool calls | 307 |
| Tool calls | 6,075 |
| **Tasks interrupted** | **1** |

The one is our own session, running `guardrope uninstall` to test a release. Blocking that is the rule.

**Is it just blind?** No. On the seven throwaway sessions where Guardrope really blocked something, the replay finds the trip in all seven. With both loop limits cut to 2, one real task is interrupted.

**Do the guards only stay quiet because everything gets mentioned?** Partly. With the "you mentioned it" exemption switched off, 2 of 297 tasks were interrupted. An earlier version interrupted 4 that way, mostly over the agent deleting its own scratch tests, so files it created itself are now exempt.

**What it doesn't show.** It's one developer. We didn't check whether some of these tasks went wrong and should have been stopped. Hand edits aren't in the transcripts; they only make blocking less likely. Thresholds were chosen after looking at totals from much of the same history, so this isn't a held-out test.

Try it on your own history. It prints totals only, and sends nothing anywhere:

```bash
go run ./benchmarks/replay
```

Add `-show` to see each trip, including the command.
