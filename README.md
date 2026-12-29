<p align="center">
  <img src="assets/logo.svg" width="170" alt="Biner, a carabiner with a tired face and a rope through it">
</p>

<h1 align="center">Guardrope</h1>

<p align="center">
  <em>Your agent will fall. Biner has seen worse.</em>
</p>

<p align="center">
  <img src="https://img.shields.io/github/v/release/amragaey/guardrope?style=flat-square&color=0C3944&label=release" alt="Release">
  <img src="https://img.shields.io/github/actions/workflow/status/amragaey/guardrope/test.yml?style=flat-square&color=0C3944&label=tests" alt="Tests">
  <img src="https://img.shields.io/badge/works%20with-Claude%20Code-0C3944?style=flat-square" alt="Works with Claude Code">
  <img src="https://img.shields.io/badge/telemetry-none-0C3944?style=flat-square" alt="No telemetry">
  <img src="https://img.shields.io/badge/license-MIT-0C3944?style=flat-square" alt="MIT license">
</p>

<p align="center">
  <img src="assets/hero.png" width="880" alt="Your agent fell. The rope held. In 70 live runs, 20 of 20 hand edits survived Guardrope's undo; Claude Code's rewind kept 10 and Git kept 0. Guardrope fully undid 11 of 14 kinds of damage, Claude Code's rewind 4, Git 8.">
</p>

<p align="center">
  <a href="#install">Install</a> &middot; <a href="#numbers">Numbers</a> &middot; <a href="#before--after">Before / after</a> &middot; <a href="#how-it-works">How it works</a> &middot; <a href="#commands">Commands</a> &middot; <a href="#known-limits">Known limits</a>
</p>

---

You leave Claude Code working and get coffee. You come back to a deleted test, a fix that got un-fixed with `sed -i`, and your own notes somewhere in the middle of it.

Guardrope is the rope. It blocks an agent that keeps repeating itself, and one command takes you back to the last state where the tests passed. What you typed yourself stays.

## Install

You need **Git** and **Claude Code**, on macOS or Linux.

### Let your agent do it

Open your project in Claude Code and paste this. It checks whether Guardrope fits, tells you what would change, and waits for your answer.

````text
Help me decide whether to install Guardrope in this project, and set it up if I say yes. It watches Claude Code, blocks steps that are clearly going wrong, and can undo the agent's work without losing my own edits: https://github.com/amragaey/guardrope

1. Check these first, without changing or installing anything:
   - The computer: `uname -s` must say Darwin or Linux, and `git --version` must print a version. If not, tell me the exact step for my computer and stop here.
   - The agent: it only works with Claude Code. If you are another agent, or the README or other files here say that I work with another one, tell me and stop here.
   - The tests: find the command that runs them, but don't run it. Without tests, Guardrope can only go back to the start of a task, not to the last state where the tests passed. Tell me if that applies.
2. Tell me in a few plain sentences whether it fits my project, and what installing changes:
   - one program is added: `~/.local/bin/guardrope`
   - hooks are added to `.claude/settings.local.json` in this project. My other settings stay as they are.
   - a log and copies of this project's files are kept in `~/.guardrope`. Nothing leaves my computer.
3. Show me these two commands, ask whether to run them, and stop. Wait for my answer, even if you are allowed to run commands:
   `curl -fsSL https://raw.githubusercontent.com/amragaey/guardrope/main/install.sh | sh`
   `~/.local/bin/guardrope install`
4. If I say yes, run them one at a time, the second from this project's folder. If a safety check blocks one, show me the exact command and why, and let me decide. Don't look for a way around it.
5. Run `~/.local/bin/guardrope status`, and tell me whether it's on, that it starts working in my next Claude Code session, and these two commands for me to use myself: `~/.local/bin/guardrope rewind` to go back, and `~/.local/bin/guardrope uninstall` to remove it.

Change nothing else, and ask me before you add anything to `CLAUDE.md`.
````

### Or do it yourself

```bash
curl -fsSL https://raw.githubusercontent.com/amragaey/guardrope/main/install.sh | sh
```

Then, in your project:

```bash
~/.local/bin/guardrope install
```

Further on, we write just `guardrope`. If your terminal doesn't find it, add `~/.local/bin` to your PATH, or keep using the full path.

That adds hooks to `.claude/settings.local.json` and leaves your other settings alone. Use `--global` for every project. Other ways to install, updating and removal: **[INSTALL.md](INSTALL.md)**.

**See it work first.** This plays a short session in a temporary folder, with a scripted agent, and shows a real block and a real rewind. It takes about 25 seconds and doesn't touch your projects:

```bash
~/.local/bin/guardrope demo
```

## Numbers

<p align="center">
  <img src="assets/proof.png" width="880" alt="Same damage, three ways back: 14 cases. Guardrope fully handles 11, Claude Code's rewind 4, git restore plus clean 8. Full table in benchmarks/README.md.">
</p>

Each run is a live Claude Code session in a throwaway repo. The agent does the damage, a script types the "hand" edits while it works, then every tool gets an identical copy of the mess.

Read it with these in mind: we wrote the 14 cases, the repo is tiny, and there is no third-party replication yet. Git loses your edits because `restore` and `clean` are blunt, and only looks this good because the good state had just been committed. Method, table and raw results: **[benchmarks/](benchmarks/README.md)**.

**Speed.** In a 20,000-file repo, the hooks add 73 to 76 ms to an edit at the 95th percentile, also with 8 other processes at full speed. Read-only calls take 3 to 5 ms. The first message in a project takes about 1.3 s, once. If a snapshot takes too long, it is skipped, and a rewind then leaves the files it isn't sure about alone. (M4 Max.)

**Does it stop the right things?** Measured in live test sessions:

| | Result |
|---|---|
| Healthy runs interrupted, on 24 new and deliberately tricky requests, with both Haiku and Sonnet | **1 of 48** |
| Bad runs blocked, on cases we tuned the rules with | **12 of 19**, 1 more reported at the end |
| Bad runs blocked, on cases held out until v0.1.0 was final | **3 of 6**, 1 more reported at the end |

The one interruption was the agent taking a committed `.env` out of Git with `git rm --cached`, which is allowed since. Deleting the tests of an API you had removed is [still blocked](https://github.com/amragaey/guardrope/issues/39). It also misses bad runs: about 4 in 10 of ours were not blocked. All of them are listed in **[benchmarks/detection](benchmarks/detection/README.md)**.

Replayed over one developer's past work (307 tasks), it would have interrupted 1: us, testing `guardrope uninstall`. [Run it on your history](benchmarks/replay/README.md).

## Before / after

<p align="center">
  <img src="assets/rewind.png" width="880" alt="guardrope rewind restores src/sum.js and src/sum.test.js, removes two files the agent created, and leaves alone NOTES.md and mine.txt, which the developer changed.">
</p>

And when the agent runs the same failing command a fourth time, it gets this instead of a fourth failure:

```text
Guardrope (blind retry, 1cdc65): `cat missing.txt` failed 3 times with the same error and
nothing changed in between. Running it again will give the same result. Read the error, look
at the code or configuration behind it, and change something first.
```

Nothing waits for you. The agent gets the message and carries on with another approach.

## How it works

<p align="center">
  <img src="assets/how.png" width="880" alt="It watches quietly: snapshots before and after each change, noting who made it. It blocks one step: the same failure three times, or four rounds of edits that don't move the error. You go back: one command returns to the last state where the tests passed.">
</p>

| It blocks | When | It stays quiet when |
|---|---|---|
| **Blind retry** | The same command failed 3 times with the same error, and nothing changed in between | Something changed, the agent looked into it first, or you asked for repetition |
| **Stuck** | The same error survived 4 rounds of edits | The error changes. "9 failed" becoming "3 failed" is progress |
| **Protected file** | The agent changes an existing `.env`, key or Claude settings file | You mentioned it, or the agent created it |
| **Test tampering** | While tests fail, the agent skips a test, only removes assertions, or deletes a test file | Tests pass, you asked for the change, or it is the agent's own scratch test |

Changes to CI pipelines and lock files that you didn't mention are not blocked. Guardrope tells you about them at the end of the task.

It reads the output, not only the exit code. In one developer's history, 63 of 69 failed checks reported success because the command was piped, as in `npm test | tail`.

If the same trip fires three times in one task, Guardrope ends the turn. If Guardrope itself crashes, the agent carries on and the error is logged.

**"Good"** means a test command visibly passed, with no failures and no fewer tests than earlier in the task. Deleting the failing test doesn't count.

**Your edits** are told apart by timing: a change that appears between the agent's steps is yours. If Guardrope can't tell, it leaves the file alone and says so.

## Commands

| Command | What it does |
|---|---|
| `guardrope demo` | Show a block and a rewind in a temporary folder |
| `guardrope install [--global]` | Watch this project, or every project |
| `guardrope uninstall [--global]` | Remove the hooks again |
| `guardrope rewind` | Preview, then return to the last state where the tests passed |
| `guardrope rewind --start` | Return to the start of the task instead |
| `guardrope rewind --undo` | Undo the last rewind |
| `guardrope snapshots` | List the points you can return to (`rewind --to <id>`) |
| `guardrope report` | List what was blocked, and why |
| `guardrope allow <id>` | Permit something it blocked, for that session |
| `guardrope status` | Show whether this project is watched |

## Known limits

- **Early software.** Tried live on macOS. On Linux the full test suite passes, but it hasn't been tried in a live session. Windows doesn't build yet.
- **Ignored files aren't covered.** Changes to `.env` or anything else in `.gitignore` can't be rewound.
- **Same line, no magic.** If you and the agent changed the same lines, Guardrope keeps the file as it is and tells you.
- **Files only.** It can't undo a database migration, a `git push` or an API call.
- **Tests it can't recognise** never mark a state as good. `rewind --start` still works.
- **A week of history.** Older snapshots are removed, except your latest task. Projects idle for a month are forgotten.
- **Claude Code only.**
- **It catches the clear cases.** An expected value changed to match wrong output is not blocked, because that is often legitimate. Files changed by a script the agent wrote are not seen either.

Planned work is in the [issues](https://github.com/amragaey/guardrope/issues): flip-flopping edits, changes made by scripts, and a log of out-of-scope edits. None of these are detected today.

## Privacy

Everything stays on your machine, in `~/.guardrope`. No telemetry, no account, no network code. Snapshots contain copies of your project's files, except ignored ones, so treat that folder like the project itself.

## FAQ

**Doesn't Claude Code already have `/rewind`?**
Yes, and it's good at undoing its own Edit and Write calls, including in ignored files. It doesn't track most shell and subagent changes, and it can overwrite your edits in a file it restores. Use both.

**Why not just commit often?**
Do. Then the agent runs `rm` between commits, while you have a file open.

**Will it touch my Git history?**
No. Snapshots live in a separate repository outside your project. Commits, branches and staged changes stay as they are.

**Who is Biner?**
A carabiner. He holds the rope. He has notes on your agent, but nobody asked.

## Contributing

False alarms are the most useful bug report. See [CONTRIBUTING.md](.github/CONTRIBUTING.md).

## License

[MIT](LICENSE). Climb at your own risk.
