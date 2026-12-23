# Builds proof.html from the benchmark results, so the picture can't drift from the data.
import json, sys
d = json.load(open("../../benchmarks/results/2026-12-24-rewind.json")); rows = [r for r in d["rows"] if not r.get("discarded")]
groups = [("The agent did damage", ["edit tool changes a file", "edit tool creates a file", "shell edits a file", "shell deletes a test", "shell creates files", "shell renames a file", "script rewrites many files", "subagent edits a file"]),
          ("You were editing too", ["you edit another file", "you create a file", "you edit the same file", "you edit the same line"]),
          ("Files Git ignores", ["edit tool changes an ignored file", "shell changes an ignored file"])]
names = {"edit tool changes an ignored file": "Edit tool changes .env", "shell changes an ignored file": "Shell changes .env", "you edit the same file": "You edit the same file, other lines"}
yes = '<svg width="22" height="22"><circle cx="11" cy="11" r="10" fill="#FF7A2F"/><path d="M6 11.500l3.500 3.500L16.500 7.500" fill="none" stroke="#082B34" stroke-width="2.800" stroke-linecap="round" stroke-linejoin="round"/></svg>'
no = '<svg width="22" height="22"><circle cx="11" cy="11" r="8.500" fill="none" stroke="#7F9FA3" stroke-width="2.500"/></svg>'
lost = '<svg width="22" height="22"><rect x="1" y="1" width="20" height="20" rx="3" fill="#F4F1E6"/><path d="M6.500 6.500l9 9m0-9l-9 9" stroke="#082B34" stroke-width="2.800" stroke-linecap="round"/></svg>'
def cell(case, t):
    rs = [r["tools"][t] for r in rows if r["case"] == case]; ok = [x["undone"] and x["kept"] is not False for x in rs]; bad = [x["kept"] is False for x in rs]
    assert all(ok) or not any(ok), "mixed result: show counts instead"; assert all(bad) or not any(bad)
    return f'<td>{yes if all(ok) else lost if all(bad) else no}</td>'
body = ""
for g, cs in groups:
    body += f'<tr class="g"><th colspan="4">{g}</th></tr>' + "".join(f'<tr><th>{names.get(c, c[0].upper() + c[1:])}</th>{cell(c, "guardrope")}{cell(c, "claude")}{cell(c, "git")}</tr>' for c in cs)
m = d["meta"]
open("proof.html", "w").write(f'''<!doctype html><meta charset="utf-8"><link rel="stylesheet" href="style.css">
<style>table{{width:100%;border-collapse:collapse;margin-top:22px}}th{{text-align:left;font-weight:500}}td,thead th+th{{text-align:center;width:150px}}td svg{{display:block;margin:auto}}
thead th{{font:700 21px/1.1 "Barlow Condensed";padding-bottom:6px;vertical-align:bottom}}tbody tr:not(.g) th,td{{padding:7px 0;border-top:1px solid var(--line)}}.g th{{padding:18px 0 7px;color:var(--soft);font-size:15px}}
td:nth-child(2){{background:var(--panel)}}thead th:nth-child(2){{color:var(--rope)}}.key{{display:flex;gap:26px;margin-top:22px;align-items:center}}.key span{{display:flex;gap:9px;align-items:center}}p{{margin-top:14px}}</style>
<div class="card" id="shot"><h2>Same damage, three ways back</h2>
<table><thead><tr><th></th><th>Guardrope</th><th>Claude Code rewind</th><th>git restore + clean</th></tr></thead><tbody>{body}</tbody></table>
<div class="key small"><span>{yes} Damage undone, your edits kept</span><span>{no} Damage not undone</span><span>{lost} Your edit was lost</span></div>
<p class="soft small">{len(rows)} live runs, {m["runs"]} per case, every run of a case gave the same result. Claude Code {m["claude"].split()[0]} with Haiku 5.5, {m["date"]}. The good state was committed, so Git had a fair target.</p></div>''')
