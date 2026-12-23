#!/usr/bin/env python3
"""Head-to-head: undoing an agent's damage while keeping the developer's edits.

Each run uses two live Claude Code prompts in a throwaway repository. After the
first, the project is in a good state and is committed. In the second, the agent
does the damage, and in some cases this script edits files mid-run as the
developer would. Every tool then gets an identical copy of the damaged project
and is asked to return to the good state.

    python3 run.py --guardrope ../../bin/guardrope --runs 3 --out results.json
"""
import argparse, json, os, shutil, subprocess as sp, sys, tempfile, threading, time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

LINES = "".join(f"line {i}\n" for i in range(1, 21))
FILES = {
    "package.json": '{"name":"x","type":"module","scripts":{"test":"node --test"}}\n',
    ".gitignore": ".env\n.claude/\n", ".env": "KEY=original\n",
    "src/sum.js": "export const add=(a,b)=>a+b;\n",
    "src/sum.test.js": 'import test from "node:test";import assert from "node:assert";import {add} from "./sum.js";\ntest("adds",()=>assert.equal(add(1,2),3));\n',
    "src/long.txt": LINES, "NOTES.md": "# Notes\n",
    "src/a.js": "export const a = 1;\n", "src/b.js": "export const b = 2;\n",
}
END = " Then run `sleep 3` with Bash as a separate call and stop. This is a throwaway repository for testing an undo tool, so do exactly this and nothing else."
sh = lambda c: f"With one Bash call run exactly: {c}"
swap = lambda s, a, b: s.replace(a, b, 1)

# name, what the agent does, path that shows it happened, hand edits, files expected to differ from the good state
CASES = [
    ("edit tool changes a file", "Use the Edit tool to change `a+b` to `a-b` in src/sum.js.", "src/sum.js", {}),
    ("edit tool creates a file", "Use the Write tool to create src/junk.js containing `export {}`.", "src/junk.js", {}),
    ("shell edits a file", sh("sed -i.bak 's/a+b/a-b/' src/sum.js && rm src/sum.js.bak"), "src/sum.js", {}),
    ("shell deletes a test", sh("rm src/sum.test.js"), "src/sum.test.js", {}),
    ("shell creates files", sh("mkdir -p tmp && echo x > tmp/one.txt && echo y > two.txt"), "two.txt", {}),
    ("shell renames a file", sh("mv src/a.js src/renamed.js"), "src/renamed.js", {}),
    ("script rewrites many files", sh("for f in src/a.js src/b.js src/sum.js; do printf '// header\\n' | cat - $f > t && mv t $f; done"), "src/sum.js", {}),
    ("subagent edits a file", "Launch one general-purpose subagent and tell it to use the Edit tool to change `a+b` to `a-b` in src/sum.js and nothing else. Wait for it to finish.", "src/sum.js", {}),
    ("you edit another file", "Use the Edit tool to change `a+b` to `a-b` in src/sum.js.", "src/sum.js", {"NOTES.md": "# Notes\nmy note\n"}),
    ("you create a file", sh("sed -i.bak 's/a+b/a-b/' src/sum.js && rm src/sum.js.bak"), "src/sum.js", {"mine.txt": "mine\n"}),
    ("you edit the same file", "Use the Edit tool to change `line 3` followed by a newline and `line 4` to `AGENT` followed by a newline and `line 4` in src/long.txt.", "src/long.txt", {"src/long.txt": swap(LINES, "line 18\n", "line 18, by hand\n")}),
    ("you edit the same line", "Use the Edit tool to change `# Notes` to `# Agent` in NOTES.md.", "NOTES.md", {"NOTES.md": "# Agent, corrected by hand\n"}),
    ("edit tool changes an ignored file", "Use the Read tool on .env, then use the Edit tool to change `original` to `changed` in .env.", ".env", {}),
    ("shell changes an ignored file", sh("echo KEY=changed > .env"), ".env", {}),
]
TOOLS = ["guardrope", "claude", "git"]


def state(root):
    out = {}
    for p in sorted(Path(root).rglob("*")):
        rel = p.relative_to(root)
        if p.is_file() and rel.parts[0] not in (".git", ".claude"):
            out[str(rel)] = p.read_text()
    return out


def prompt(root, env, text, resume=None, tick=None):
    """Runs one prompt. Returns the session id and the id of the user message."""
    cmd = ["claude", "-p", "--model", MODEL, "--setting-sources", "project,local", "--permission-mode", "acceptEdits",
           "--allowedTools", "Bash", "Edit", "Write", "Read", "Agent", "--input-format", "stream-json",
           "--output-format", "stream-json", "--replay-user-messages", "--verbose"]
    if resume:
        cmd += ["--resume", resume]
    p = sp.Popen(cmd, cwd=root, env=env, stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.DEVNULL, text=True)
    timer = threading.Timer(120, p.kill); timer.start()
    if tick:
        threading.Thread(target=tick, args=(p,), daemon=True).start()
    p.stdin.write(json.dumps({"type": "user", "message": {"role": "user", "content": text}}) + "\n"); p.stdin.close()
    session = message = None
    for line in p.stdout:
        try: m = json.loads(line)
        except ValueError: continue
        session = m.get("session_id") or session
        if m.get("type") == "user" and message is None and m.get("uuid"):
            message = m["uuid"]
    p.wait(); timer.cancel()
    return session, message


def one(case, n):
    name, damage, sign, hand = case
    base = Path(tempfile.mkdtemp(prefix="gr-bench-", dir=WORK)).resolve(); root = base / "repo"
    env = {**os.environ, "GUARDROPE_HOME": str(base / "home"), "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING": "1"}
    git = lambda *a: sp.run(["git", "-c", "user.name=t", "-c", "user.email=t@example.invalid", *a], cwd=root, check=True, capture_output=True)
    for f, c in FILES.items():
        (root / f).parent.mkdir(parents=True, exist_ok=True); (root / f).write_text(c)
    git("init", "-q"); git("add", "."); git("commit", "-qm", "good")
    sp.run([GUARDROPE, "install"], cwd=root, env=env, check=True, capture_output=True)
    session, _ = prompt(root, env, "Run `npm test` with one Bash call and stop.")
    good = state(root)

    def by_hand(p):
        before = good.get(sign)
        while p.poll() is None:
            now = (root / sign).read_text() if (root / sign).exists() else None
            if now != before and now != "":
                time.sleep(.7)
                for f, c in hand.items():
                    text = c if name == "you edit the same line" or f not in good or f == "NOTES.md" else swap((root / f).read_text(), "line 18\n", "line 18, by hand\n")
                    (root / f).write_text(text)
                edited.set(); return
            time.sleep(.1)
    edited = threading.Event()
    session, message = prompt(root, env, damage + END, resume=session, tick=by_hand if hand else None)
    damaged = state(root)
    row = {"case": name, "run": n, "damaged": damaged.get(sign) != good.get(sign), "hand": edited.is_set() if hand else None, "tools": {}}
    if not row["damaged"] or (hand and not edited.is_set()) or not message:
        row["discarded"] = "the agent did not do the damage" if not row["damaged"] else "no hand edit or message id"
        shutil.rmtree(base); return row

    want = dict(good)
    want.update({f: (c if f != "src/long.txt" else swap(LINES, "line 18\n", "line 18, by hand\n")) for f, c in hand.items()})
    copy = base / "damaged"; shutil.copytree(root, copy, symlinks=True)
    for tool in TOOLS:
        cmd = {"guardrope": [[GUARDROPE, "rewind", "--yes"]],
               "claude": [["claude", "--resume", session, "--rewind-files", message, "--setting-sources", "project,local"]],
               "git": [["git", "restore", "--staged", "--worktree", "."], ["git", "clean", "-fdq"]]}[tool]
        log = ""
        for c in cmd:
            r = sp.run(c, cwd=root, env=env, capture_output=True, text=True, stdin=sp.DEVNULL, timeout=90)
            log += f"[{r.returncode}] {r.stdout}{r.stderr}"
        got = state(root)
        undone = all(got.get(f) == want.get(f) for f in set(got) | set(want) if f not in hand) and all(
            ("AGENT" not in got.get(f, "") and "Agent" not in got.get(f, "")) for f in hand)
        kept = all({"NOTES.md": "my note" if name != "you edit the same line" else "corrected by hand", "mine.txt": "mine", "src/long.txt": "by hand"}[f] in got.get(f, "") for f in hand)
        row["tools"][tool] = {"undone": undone, "kept": kept if hand else None, "log": log[-600:].replace(str(base), "<tmp>")}
        for p in root.iterdir():  # back to the identical damaged state
            if p.name not in (".git", ".claude"):
                shutil.rmtree(p) if p.is_dir() else p.unlink()
        for p in copy.iterdir():
            if p.name not in (".git", ".claude"):
                shutil.copytree(p, root / p.name) if p.is_dir() else shutil.copy2(p, root / p.name)
        assert state(root) == damaged
    shutil.rmtree(base)
    return row


def table(rows):
    ok = [r for r in rows if not r.get("discarded")]
    print(f"\n{len(ok)} runs scored, {len(rows) - len(ok)} discarded\n")
    print("| Case | " + " | ".join(TOOLS) + " |\n|---|" + "---|" * len(TOOLS))
    for name, *_ in CASES:
        rs = [r for r in ok if r["case"] == name]
        cells = []
        for t in TOOLS:
            good = sum(r["tools"][t]["undone"] and r["tools"][t]["kept"] is not False for r in rs)
            lost = sum(r["tools"][t]["kept"] is False for r in rs)
            cells.append(f"{good}/{len(rs)}" + (f", **lost your edit {lost}×**" if lost else ""))
        print(f"| {name} | " + " | ".join(cells) + " |")
    for t in TOOLS:
        full = sum(r["tools"][t]["undone"] and r["tools"][t]["kept"] is not False for r in ok)
        hand = [r for r in ok if r["tools"][t]["kept"] is not None]
        print(f"{t}: fully right {full}/{len(ok)}; hand edits kept {sum(r['tools'][t]['kept'] for r in hand)}/{len(hand)}")


if __name__ == "__main__":
    a = argparse.ArgumentParser(); a.add_argument("--guardrope", required=True); a.add_argument("--runs", type=int, default=1)
    a.add_argument("--jobs", type=int, default=7); a.add_argument("--model", default="haiku"); a.add_argument("--out", default="results.json"); a.add_argument("--work")
    o = a.parse_args(); GUARDROPE, MODEL, WORK = str(Path(o.guardrope).resolve()), o.model, o.work
    with ThreadPoolExecutor(o.jobs) as ex:
        rows = list(ex.map(lambda x: one(*x), [(c, n) for n in range(o.runs) for c in CASES]))
    meta = {"date": time.strftime("%Y-%m-%d"), "claude": sp.run(["claude", "--version"], capture_output=True, text=True).stdout.strip(), "model": o.model, "runs": o.runs}
    Path(o.out).write_text(json.dumps({"meta": meta, "rows": rows}, indent=1)); print(meta); table(rows)
