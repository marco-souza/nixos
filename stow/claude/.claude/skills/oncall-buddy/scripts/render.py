#!/usr/bin/env python3
"""Render the on-call buddy's artifact page from ~/.claude/oncall into ~/.claude/oncall/site/index.html.

The page is the buddy's source of truth across sessions: it shows the ticks of the last 7 days, the open incidents,
the sessions, and embeds state.json in <script type="application/json" id="oncall-state"> so the next session can
pick up from it. Usage: render.py [COPY_PATH]. Also writes a copy to COPY_PATH (the session's scratchpad, which publish_files may
attach; ~/.claude/oncall is outside what it may read). Prints the paths written.
"""
import html
import json
import re
import sys
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path.home() / ".claude" / "oncall"
OUT = ROOT / "site" / "index.html"
TICK = re.compile(r"^(\d\d):(\d\d) UTC\s+(✅|⚠️|🔴)?\s*(.*)$")
EVENT = re.compile(r"^(\d\d):(\d\d) (?!UTC)(.+)$")
URL = re.compile(r"https://[^\s)\]]+")
FIRST, SLOTS = 11 * 60, 60  # grid columns: 10-minute slots from 11:00 to 20:50 UTC (09:00-17:50 local is 12:00-20:50)
FINAL = ("resolved", "canceled")


def esc(s):
    return html.escape(str(s if s is not None else ""), quote=True)


def linkify(s):
    out, last = [], 0
    for m in URL.finditer(s):
        out += [esc(s[last : m.start()]), f'<a href="{esc(m.group())}">{esc(m.group().rsplit("/", 1)[-1])}</a>']
        last = m.end()
    return "".join(out) + esc(s[last:])


def parse_day(path):
    """Ticks (time, level, first line, whole block) and events (time, text) of one daily log."""
    ticks, events, cur = [], [], None
    for line in path.read_text().splitlines():
        if m := TICK.match(line):
            level = {"✅": "q", "⚠️": "w", "🔴": "i"}.get(m[3] or "", "q")
            cur = {"t": f"{m[1]}:{m[2]}", "min": int(m[1]) * 60 + int(m[2]), "lvl": level, "head": line, "body": [line]}
            ticks.append(cur)
        elif (m := EVENT.match(line)) and not line.startswith(("mycelium", "alerts", "logs", "email", "incidents")):
            events.append({"t": f"{m[1]}:{m[2]}", "text": m[3]})
            cur = None
        elif cur and line.strip():
            cur["body"].append(line)
    return ticks, events


def grid_row(day, ticks):
    cells = [""] * SLOTS
    titles = [""] * SLOTS
    for t in ticks:
        i = (t["min"] - FIRST) // 10
        if 0 <= i < SLOTS and (not cells[i] or "qwi".index(t["lvl"]) > "qwi".index(cells[i])):
            cells[i], titles[i] = t["lvl"], t["head"]
    tds = "".join(f'<i class="{c or "e"}" title="{esc(ti)}"></i>' for c, ti in zip(cells, titles))
    return f'<div class="day"><b>{esc(day[5:])}</b><div class="cells">{tds}</div></div>'


def incident_rows(incidents):
    rows = []
    for x in sorted(incidents, key=lambda x: x.get("first_seen", ""), reverse=True):
        links = []
        if x.get("ticket"):
            links.append(f'<a href="https://jira.mongodb.org/browse/{esc(x["ticket"])}">{esc(x["ticket"])}</a>')
        if x.get("pr"):
            links.append(f'<a href="{esc(x["pr"])}">PR #{esc(x["pr"].rstrip("/").rsplit("/", 1)[-1])}</a>')
        if x.get("report"):
            links.append(f'<a href="{esc(x["report"])}">RCA</a>')
        st = str(x.get("status", ""))
        cls = "done" if st.startswith(FINAL) else "open"
        extra = f' · verify ok {x["verify_ok"]}' if st == "verifying" else ""
        rows.append(
            f'<tr class="{cls}"><td>{esc(x.get("id"))}</td><td>{esc(x.get("key"))}</td>'
            f"<td>{esc(st)}{esc(extra)}</td><td>{esc((x.get('first_seen') or '')[5:16].replace('T', ' '))}</td>"
            f'<td>{" · ".join(links)}</td></tr>'
        )
    return "".join(rows)


def main():
    state = json.loads((ROOT / "state.json").read_text())
    every = {p.stem: parse_day(p) for p in sorted(ROOT.glob("20[0-9][0-9]-[01][0-9]-[0-3][0-9].md"))}
    parsed = dict(list(every.items())[-7:])  # the grid shows the last 7 days; History shows every day
    open_n = sum(1 for x in state.get("incidents", []) if not str(x.get("status", "")).startswith(FINAL))
    stopped = state.get("stopped")
    last = (state.get("last_tick") or "")[:16].replace("T", " ")
    if stopped:
        verdict = f"Stopped {esc(stopped.get('at', '')[11:16])} UTC: {esc(stopped.get('reason', ''))}"
    elif state.get("job_id"):
        verdict = f"Watching. Last tick {esc(last)} UTC"
    else:
        verdict = f"Not running. Last tick {esc(last)} UTC"
    latest = next((t for d in reversed(list(parsed.values())) for t in reversed(d[0])), None)
    # The page's colour follows the latest tick: green quiet, yellow watching, vermilion incident.
    lvl = latest["lvl"] if latest else "q"
    lvl_word = {"q": "All quiet", "w": "Watching", "i": "Incident"}[lvl]
    sessions = state.get("sessions", [])[-10:]
    sess_rows = "".join(
        f"<tr><td>{esc(s.get('started', '')[:16].replace('T', ' '))}</td><td>{esc(s.get('gap_min', '–'))} min</td>"
        f"<td>{esc(s.get('ended', '')[:16].replace('T', ' ') or 'running')}</td><td>{esc(s.get('reason', ''))}</td></tr>"
        for s in reversed(sessions)
    )
    def day_block(day, t, ev, open_=False):
        n = {k: sum(1 for x in t if x["lvl"] == k) for k in "qwi"}
        runs = sorted(
            [(x["min"], f'<div class="run {x["lvl"]}"><pre>{linkify(chr(10).join(x["body"]))}</pre></div>') for x in t]
            + [(int(e["t"][:2]) * 60 + int(e["t"][3:]), f'<p class="ev">{esc(e["t"])} {linkify(e["text"])}</p>') for e in ev],
            key=lambda r: -r[0],
        )
        return (
            f'<details class="hday"{" open" if open_ else ""}><summary><h3>{esc(day)}</h3><p class="counts">{len(t)} runs · '
            f'<span class="q">{n["q"]} quiet</span> · <span class="w">{n["w"]} watching</span> · '
            f'<span class="i">{n["i"]} incident</span></p></summary>{"".join(r for _, r in runs)}</details>'
        )

    # Every day collapsed except the latest one.
    history = "".join(day_block(day, t, ev, i == 0) for i, (day, (t, ev)) in enumerate(reversed(list(every.items()))))
    hours = "".join(f"<span>{h:02d}</span>" for h in range(FIRST // 60, FIRST // 60 + SLOTS // 6))
    state_json = json.dumps(state, indent=1, ensure_ascii=False).replace("</", "<\\/")
    now = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M")

    page = f"""<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<title>On-call buddy</title>
<meta name="claude:search" content="A status log for an automated on-call watcher of website production apps. Its colour shows the current state: green when quiet, yellow when watching, vermilion during an incident. It shows a grid of monitoring ticks per day, the latest run, the open incidents with their tickets, pull requests and RCA reports, past sessions, and a History tab with every run. Also called an on-call journal or monitoring run log.">
<meta name="viewport" content="width=device-width,initial-scale=1">
<link rel="preconnect" href="https://fonts.googleapis.com"><link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Sofia+Sans+Condensed:wght@800&family=Instrument+Sans:wght@400;600&display=swap" rel="stylesheet">
<style>
:root{{color-scheme:light dark;--bg:light-dark(#fff,#0f1312);--ink:light-dark(#111,#eef2f0);--mut:light-dark(#5f6664,#9aa5a1);--q:light-dark(#15803d,#1f9d55);--w:#ffc61a;--i:#ff4a1c;--e:light-dark(#eef1f0,#1c2321);--line:light-dark(#e2e6e4,#26302d)}}
body.q{{--s:var(--q);--on:#fff}}body.w{{--s:var(--w);--on:#111}}body.i{{--s:var(--i);--on:#fff}}
:root[data-theme=light]{{color-scheme:light}}:root[data-theme=dark]{{color-scheme:dark}}
*{{box-sizing:border-box;min-width:0}}
body{{margin:0;background:var(--bg);color:var(--ink);font:16px/1.55 "Instrument Sans",system-ui,sans-serif;overflow-x:clip}}
.band{{padding-block:clamp(24px,4vw,56px);padding-inline:max(5vw,16px);max-width:1340px;margin:auto}}
h1{{font:800 clamp(40px,7vw,72px)/1 "Sofia Sans Condensed",sans-serif;margin:0}}
h2{{font:800 clamp(26px,4vw,36px)/1.05 "Sofia Sans Condensed",sans-serif;margin:0 0 14px}}
.verdict{{font-size:19px;margin:10px 0 0;display:flex;flex-wrap:wrap;gap:6px 12px;align-items:center}}
.pill{{background:var(--s);color:var(--on);font-weight:600;padding:2px 12px;border-radius:99px}}
nav{{display:flex;gap:4px;margin-top:22px;border-bottom:1px solid var(--line)}}
nav a{{text-decoration:none;padding:10px 16px;min-height:44px;font-weight:600;color:var(--mut);border-bottom:3px solid transparent;margin-bottom:-1px}}
nav a[aria-current]{{color:var(--ink);border-color:var(--s)}}
[data-view][hidden]{{display:none}}.band.head{{padding-bottom:0}}[data-view]>.band:first-child{{padding-top:24px}}
.meta{{color:var(--mut);font-size:14px}}
.grid{{margin-top:26px}}
.day{{display:grid;grid-template-columns:52px minmax(0,1fr);gap:8px;align-items:center;margin-bottom:6px}}
.day b{{font-weight:600;font-size:14px;color:var(--mut)}}
.cells{{display:grid;grid-template-columns:repeat({SLOTS},minmax(0,1fr));gap:2px}}
.cells i{{height:clamp(22px,4vw,40px);background:var(--e)}}
.cells i.q{{background:var(--q)}}.cells i.w{{background:var(--w)}}.cells i.i{{background:var(--i)}}
.hours{{display:grid;grid-template-columns:52px repeat({SLOTS // 6},minmax(0,1fr));gap:8px 0;font-size:13px;color:var(--mut)}}
.hours::before{{content:"UTC"}}
.key{{display:flex;flex-wrap:wrap;gap:16px;font-size:14px;color:var(--mut);margin-top:10px}}
.key span::before{{content:"";display:inline-block;width:12px;height:12px;margin-right:6px;vertical-align:-1px;background:var(--c)}}
.latest{{background:var(--s);color:var(--on)}}.latest pre{{font-size:14px;margin:0;white-space:pre-wrap}}.latest a{{color:inherit}}
.hday{{border-top:1px solid var(--line);padding:0}}.hday[open]{{padding-bottom:16px}}
.hday summary{{display:grid;grid-template-columns:auto minmax(0,1fr);column-gap:12px;align-items:center;padding:14px 0;list-style:none;cursor:pointer;min-height:44px}}
.hday summary::-webkit-details-marker{{display:none}}
.hday summary::before{{content:"";width:9px;height:9px;border:solid var(--mut);border-width:0 2px 2px 0;transform:rotate(-45deg);transition:transform .15s;grid-row:span 2}}
.hday[open] summary::before{{transform:rotate(45deg)}}
.hday summary:focus-visible{{outline:2px solid var(--s);outline-offset:2px}}
@media(prefers-reduced-motion:reduce){{.hday summary::before{{transition:none}}}}
.hday h3{{font:800 26px/1.1 "Sofia Sans Condensed",sans-serif;margin:0}}.counts{{color:var(--mut);font-size:14px;margin:2px 0 0}}
.counts .q{{color:var(--q)}}.counts .w{{color:light-dark(#a07a00,var(--w))}}.counts .i{{color:var(--i)}}
.run{{border-left:6px solid var(--c);padding:6px 0 6px 12px;margin-bottom:8px}}.run.q{{--c:var(--q)}}.run.w{{--c:var(--w)}}.run.i{{--c:var(--i)}}
.run pre{{margin:0;font-size:13px;white-space:pre-wrap}}
table{{border-collapse:collapse;width:100%;font-size:15px}}
th,td{{text-align:left;padding:8px 10px 8px 0;border-bottom:1px solid var(--line);vertical-align:top}}
th{{font-weight:600;color:var(--mut)}}tr.done{{color:var(--mut)}}tr.open td:first-child{{font-weight:600}}
a{{color:inherit}}
details{{border-top:1px solid var(--line);padding:10px 0}}summary{{cursor:pointer;font-weight:600;min-height:44px;display:flex;align-items:center}}
details pre{{white-space:pre-wrap;font-size:13px;margin:0 0 12px;padding-left:10px;border-left:3px solid var(--line)}}
.ev{{margin:0 0 8px;font-size:14px;color:var(--mut)}}
pre,.scroll{{overflow-x:auto}}code{{overflow-wrap:anywhere}}
@media(max-width:600px){{table{{font-size:13px}}.stack thead{{display:none}}.stack tr{{display:grid;padding-block:10px}}.stack td{{display:flow-root;border:0;padding:3px 0;padding-inline-start:8em;text-align:start}}.stack td::before{{content:attr(data-l);float:inline-start;width:7.5em;margin-inline-start:-8em;white-space:normal}}.stack td:empty{{display:none}}.hours span:nth-child(odd){{visibility:hidden}}}}
</style><script>new MutationObserver(()=>{{for(const c of document.querySelectorAll('.stack td:not([data-l])')){{let i=0,p=c;while(p=p.previousElementSibling)i+=p.colSpan;c.dataset.l=c.closest('table').rows[0].cells[i]?.textContent||''}}}}).observe(document,{{childList:true,subtree:true}})</script></head>
<body class="{lvl}">
<section class="band head">
<h1>On-call buddy</h1>
<p class="verdict"><span class="pill">{lvl_word}</span> {verdict} · {open_n} open</p>
<p class="meta">mycelium, careers, blog and mongodbcom in prod, every 10 minutes on weekdays. Page rendered {now} UTC.</p>
<nav><a href="#now" id="tab-now">Now</a><a href="#history" id="tab-history">History</a></nav>
</section>
<div data-view="now">
<section class="band">
<div class="grid">{"".join(grid_row(d, t) for d, (t, _) in parsed.items())}<div class="hours">{hours}</div></div>
<div class="key"><span style="--c:var(--q)">quiet</span><span style="--c:var(--w)">watching</span><span style="--c:var(--i)">incident</span><span style="--c:var(--e)">no tick</span></div>
</section>
<div class="latest"><section class="band"><h2>Latest tick</h2><pre>{linkify(chr(10).join(latest["body"])) if latest else "No tick yet."}</pre></section></div>
<section class="band"><h2>Incidents</h2><table class="stack"><thead><tr><th>Id</th><th>Key</th><th>Status</th><th>First seen UTC</th><th>Links</th></tr></thead><tbody>{incident_rows(state.get("incidents", []))}</tbody></table></section>
<section class="band"><h2>Sessions</h2><table><thead><tr><th>Started UTC</th><th>Gap</th><th>Ended</th><th>Why</th></tr></thead><tbody>{sess_rows or '<tr><td colspan="4">No session recorded yet.</td></tr>'}</tbody></table></section>
</div>
<div data-view="history" hidden><section class="band"><h2>Every run</h2>{history}</section></div>
<script type="application/json" id="oncall-state">{state_json}</script>
<script>{{
const show=()=>{{const v=location.hash==="#history"?"history":"now";
for(const el of document.querySelectorAll("[data-view]"))el.hidden=el.dataset.view!==v;
for(const a of document.querySelectorAll("nav a"))a.toggleAttribute("aria-current",a.id==="tab-"+v)}};
addEventListener("hashchange",show);show();
}}</script>
</body></html>
"""
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(page)
    print(OUT)
    if len(sys.argv) > 1:
        Path(sys.argv[1]).write_text(page)
        print(sys.argv[1])


if __name__ == "__main__":
    sys.exit(main())
