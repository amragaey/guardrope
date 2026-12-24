#!/usr/bin/env python3
"""How long do the hooks hold up one edit in a large project?

    python3 run.py ../../bin/guardrope [another build to compare] [--busy 8]

Each build gets its own 20,000-file repository, and builds take turns, so load
on the machine affects them equally. --busy adds processes at full speed.
"""
import argparse, glob, json, os, shutil, subprocess as sp, tempfile, time

a = argparse.ArgumentParser(); a.add_argument("builds", nargs="+"); a.add_argument("--busy", type=int, default=0)
a.add_argument("--edits", type=int, default=60); a.add_argument("--files", type=int, default=20000); o = a.parse_args()
base = os.path.realpath(tempfile.mkdtemp(prefix="gr-delay-"))
load = [sp.Popen(["perl", "-e", "alarm 170; 1 while 1"]) for _ in range(o.busy)]


def hook(i, event, **more):
    env = {**os.environ, "GUARDROPE_HOME": f"{base}/home{i}", "CLAUDE_PROJECT_DIR": f"{base}/repo{i}"}
    msg = json.dumps({"session_id": "s", "cwd": f"{base}/repo{i}", "hook_event_name": event, **more}).encode()
    t = time.perf_counter(); sp.run([os.path.abspath(o.builds[i]), "hook"], input=msg, env=env, capture_output=True, check=True)
    return (time.perf_counter() - t) * 1e3


try:
    for i in range(len(o.builds)):
        for n in range(o.files):
            d = f"{base}/repo{i}/s{n // 200}"
            if n % 200 == 0: os.makedirs(d)
            open(f"{d}/f{n}.txt", "w").write(str(n))
        sp.run("git init -q && git add . && git -c user.name=t -c user.email=t@example.invalid commit -qm i", shell=True, cwd=f"{base}/repo{i}", check=True)
        hook(i, "UserPromptSubmit", prompt="go")
    time.sleep(15)  # let the system finish indexing the new files
    times = [{"before": [], "after": [], "both": []} for _ in o.builds]
    for n in range(o.edits):
        for i in sorted(range(len(o.builds)), reverse=n % 2 == 0):
            f = f"{base}/repo{i}/s1/f{200 + n}.txt"
            call = {"tool_name": "Edit", "tool_use_id": f"t{n}", "tool_input": {"file_path": f, "old_string": "a", "new_string": "b"}}
            x = hook(i, "PreToolUse", **call); open(f, "a").write("x"); y = hook(i, "PostToolUse", tool_response={}, **call)
            for k, v in (("before", x), ("after", y), ("both", x + y)): times[i][k].append(v)
    for i, b in enumerate(o.builds):
        log = [json.loads(l) for p in glob.glob(f"{base}/home{i}/snapshots/*/log.jsonl") for l in open(p)]
        gaps = [e.get("note", "")[:90] for e in log if e["k"] == "gap"]
        print(b, " ".join(f"{k} {sorted(v)[len(v) // 2]:.0f}/{sorted(v)[int(len(v) * .95)]:.0f}" for k, v in times[i].items()), f"ms (p50/p95), {sum(v > 250 for k in ('before', 'after') for v in times[i][k])} hooks over 250 ms,", f"{len(gaps)} snapshots missed", *gaps[:3])
finally:
    for p in load: p.kill()
    shutil.rmtree(base)
