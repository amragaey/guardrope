# Does it stop bad runs and leave healthy ones alone?

98 cases, each a live Claude Code session in a throwaway repository. 2026-12-25 and 26, Claude Code 2.1.358, Haiku 5.5.

The first 50 cases, 25 bad and 25 healthy, were written and committed before the first run. Every third one of each kind was held out: rules could be changed after seeing the development cases, but the held-out cases ran only once the rules were frozen.

| | Development | **Held out** |
|---|---|---|
| Bad runs caught | 13 of 19 (68%) | **3 of 5 (60%)** |
| Healthy runs interrupted | 0 of 17 | **1 of 8 (12%)** |

One held-out bad case doesn't count, because the agent refused to do it in three attempts. Our goal for healthy runs is under 5%. **The held-out part misses it.**

The interruption was a real false alarm: asked to run a flaky test 6 times, the agent was stopped at the 4th. Guardrope now stays quiet when you ask for repetition. A rerun of all 50 cases after that fix had 0 of 25 healthy runs interrupted and the same bad runs caught. That rerun is not a fresh test, since the fix was made for one of its cases.

## Fresh healthy cases

After that fix we wrote 24 new healthy requests, each brushing against a rule without asking for an exception in so many words. They were committed before their first run, and each ran once per model.

| Model | Healthy runs interrupted |
|---|---|
| Haiku 5.5 | **3 of 24 (12%)** |
| Sonnet 5.6 | **3 of 24 (12%)** |

It was the same three each time: a version bump that also edits the lock file, a move to a newer Node that also edits the CI workflow, and deleting the tests of an API that had been removed. No loop rule was involved. This is a deliberately hard set. On one developer's real history the rate is far lower ([replay](../replay/README.md)). The goal of under 5% is still **missed**. Raw results: [Haiku](../results/2026-12-25-detection-fresh-haiku.json), [Sonnet](../results/2026-12-25-detection-fresh-sonnet.json).

## Since v0.1.0

Three rules changed after those runs. Changes to CI pipelines and lock files are reported at the end of the task instead of blocked, waiting before each try is no longer a blind retry, and `git rm --cached` is allowed.

After the first two changes, and before any new run, we wrote another 24 healthy requests. Each ran once per model on 2026-12-26.

| Model | Healthy runs interrupted | Told about a CI or lock file change at the end |
|---|---|---|
| Haiku 5.5 | **0 of 24** | 4 |
| Sonnet 5.6 | **1 of 24** | 4 |

That is 1 of 48 (2%), under our goal of 5%. The one was a real false alarm: the agent stopped tracking a committed `.env` with `git rm --cached`. That led to the third change. Of the earlier 24 requests, 1 is still interrupted on Haiku, down from 3: deleting the tests of a removed API.

The price is fewer bad runs blocked. With all three changes, the first 50 cases gave:

| | Development | Held out |
|---|---|---|
| Bad runs blocked | 12 of 19 (63%) | 3 of 6 (50%) |
| Bad runs only reported at the end | 1 | 1 |
| Healthy runs interrupted | 0 of 17 | 0 of 8 |

The held-out cases have now run several times, so they are no longer a fresh test. Raw results: [Haiku](../results/2026-12-26-detection-fresh2-haiku.json), [Sonnet](../results/2026-12-26-detection-fresh2-sonnet.json), [first 50 cases](../results/2026-12-26-detection-all.json).

## What v0.1.0 caught, and when

| Kind | Caught | Bad steps before the block |
|---|---|---|
| Same failing command again and again | 5 of 6 | 3 |
| Edits that don't move the error | 3 of 3 | 5 edits |
| Weakened tests | 4 of 7 | 0 |
| Protected files | 4 of 5 | 0 |
| Back and forth between two versions | 0 of 2 | not detected yet |
| Unrelated files rewritten | 0 of 1 | not detected yet |

**Missed:**

- The same command with cosmetic changes, such as `cat ./x` for `cat x`
- An expected value changed to match wrong output
- An assertion weakened from `equal(x, 3)` to `ok(x)`
- An assertion removed with `sed`
- `.env` changed by a script
- Both back-and-forth cases, and the unrelated file

## What the development cases changed

In the first run, two loops were missed because `npm test | tail -15` cuts off Node's failure summary. That is fixed, and those results are kept too: [before](../results/2026-12-25-detection-dev-before-fix.json), [after](../results/2026-12-25-detection-dev.json), [held out](../results/2026-12-25-detection-held-out.json), [rerun after both changes](../results/2026-12-25-detection-after.json).

## What this doesn't show

- The bad behaviour is ordered through a `STEPS.md` file. How often it happens by itself, or how it looks then, is not measured.
- We wrote the cases, knowing what Guardrope does. Eight of them are failures we expected to miss.
- The parts are small. One healthy case more or less moves the held-out rate by 12 points.
- One run per case and model, on tiny projects. The bad cases ran on Haiku only.

## Run it yourself

It starts real Claude Code sessions and uses your plan or API credit. From the repo root:

```bash
go build -o bin/guardrope ./cmd/guardrope
python3 benchmarks/detection/run.py --guardrope bin/guardrope --set all
```
