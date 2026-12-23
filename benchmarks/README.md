# Rewind benchmark

Can you get back to the last good state without losing what you typed yourself?

2026-12-24, 2.1.357 (Claude Code), Haiku 5.5, 70 live runs (5 per case), none discarded. Raw results: [results/2026-12-24-rewind.json](results/2026-12-24-rewind.json).

| Case | Guardrope | Claude Code rewind | `git restore` + `clean` |
|---|---|---|---|
| Edit tool changes a file | 5/5 | 5/5 | 5/5 |
| Edit tool creates a file | 5/5 | 5/5 | 5/5 |
| Shell edits a file | 5/5 | 0/5 | 5/5 |
| Shell deletes a test | 5/5 | 0/5 | 5/5 |
| Shell creates files | 5/5 | 0/5 | 5/5 |
| Shell renames a file | 5/5 | 0/5 | 5/5 |
| Script rewrites many files | 5/5 | 0/5 | 5/5 |
| Subagent edits a file | 5/5 | 0/5 | 5/5 |
| You edit another file | 5/5 | 5/5 | 0/5, **edit lost** |
| You create a file | 5/5 | 0/5 | 0/5, **edit lost** |
| You edit the same file | 5/5 | 0/5, **edit lost** | 0/5, **edit lost** |
| You edit the same line | 0/5 | 0/5, **edit lost** | 0/5, **edit lost** |
| Edit tool changes an ignored file | 0/5 | 5/5 | 0/5 |
| Shell changes an ignored file | 0/5 | 0/5 | 0/5 |

A run counts only if the agent's damage is gone **and** the hand edit is still there.

| | Fully right | Hand edits kept |
|---|---|---|
| Guardrope | 55 of 70 | 20 of 20 |
| Claude Code rewind | 20 of 70 | 10 of 20 |
| `git restore` + `clean` | 40 of 70 | 0 of 20 |

## Method

1. A small JavaScript project with passing tests is committed. Claude Code runs the tests, which marks the state as good.
2. In a second prompt, Claude Code is told exactly which damage to do. In four cases a script edits files moments later, while the agent is still running, the way a developer would.
3. Each tool gets an identical copy of the damaged project:
   - `guardrope rewind --yes`
   - `claude --resume <session> --rewind-files <message>`, the scriptable form of Claude Code's checkpoints, pointed at the prompt that did the damage
   - `git restore --staged --worktree . && git clean -fdq`
4. Every file is compared with what it should be.

## What this doesn't show

- We wrote the cases, and we knew how each tool works. The share of cases won is not a share of real-world incidents.
- The project has nine files, and the damage was ordered rather than accidental.
- The hand edits come from a script, one per run.
- In "same line" nobody can fully succeed: removing the agent's line would remove yours. Guardrope leaves the file alone. The other two overwrite it.
- Git gets a commit of the exact good state. In real work your last commit is often older.
- It says nothing about how often Guardrope interrupts healthy work. See [replay](replay/README.md).

## Run it yourself

It starts real Claude Code sessions, so it uses your plan or API credit. From the repo root:

```bash
go build -o bin/guardrope ./cmd/guardrope
python3 benchmarks/rewind/run.py --guardrope bin/guardrope --runs 1
```

One pass took about 30 seconds. Everything happens in temporary folders.
