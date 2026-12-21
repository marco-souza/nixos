---
name: oncall-buddy
description:
  Use when Marco asks for an on-call buddy, to watch or babysit mongodb.com / mycelium production, to keep an eye on the
  website Grafana dashboards, alerts and Splunk logs, or to report on prod health every few minutes; also on
  "/oncall-buddy tick" and "/oncall-buddy stop".
---

# On-call buddy

Watch the website apps in prod (mycelium, careers, blog, mongodbcom) every 10 minutes during Marco's working hours and
give a short report. When something needs a closer look, start an investigation agent in its own pane of the `oncall`
Rex session. When it needs a code fix, the agent opens a draft PR; you tell Marco, then watch the fix until prod shows
it worked.

The **"On-call buddy" artifact** is the source of truth across sessions. `scripts/render.py` builds it from `state.json`
and the daily logs (a Now tab: the last 7 days of ticks, the latest tick, incidents and sessions; a History tab: every
run, quiet ones included). Its colour follows the latest tick's first-line icon: ✅ green, ⚠️ yellow, 🔴 vermilion, so
that icon must be honest. It embeds `state.json` in `<script type="application/json" id="oncall-state">`. Every tick
republishes it, so the next session, on this machine or another, starts from where the last one stopped.

All browser work is in two scripts next to this file: `scripts/grafana.js` and `scripts/splunk.js`. Each defines
`window.__oncall` in its tab and returns a compact verdict, so a tick is two calls per tab. For deeper digging, the
investigation agents use the mycelium-rca skill's queries
(`/Users/marco/w/mongodb/mycelium/.claude/skills/mycelium-rca/references/queries.md`).

## Rules

1. **Monitoring is read-only.** No kubectl, no Grafana or Splunk edits, no silences, no restarts, no deploys.
2. **Corp hosts only through the browser** (chrome-relay `browser_*`), in the buddy's own two tabs. Never `curl`
   Grafana, Splunk, rc or staging. Never load a Grafana URL with `?orgId=`.
3. **Never send or post anything**: no Slack, email or PR comments, and no Jira write except one: the `[rca]` ticket
   created before an investigation starts ("Starting an investigation", step 2). The PR is the only other thing written,
   and only by an investigation agent.
4. **Never merge a PR, never mark one ready, never edit its title.** Never push to `develop`, `staging`, `main` or
   `master`.
5. **One investigation per incident.** At most 2 run at once. A third incident is listed in the report as "queued".
6. **A check that fails is skipped for this tick** (an error, or still `running` after 4 reads) and shows as
   `<check>: failed (<error>)` in the report. The next tick starts it fresh.

## Arguments

| Argument | Do                                           |
| -------- | -------------------------------------------- |
| (none)   | Start: the setup below, then run a tick now. |
| `tick`   | Run one tick.                                |
| `stop`   | Stop (below) with reason `stopped by Marco`. |

**Stop**: `CronDelete` the job in `state.json`, set `job_id` to null, set `state.stopped` to `{at, reason}` and the
current session's `ended` and `reason`, append `HH:MM buddy stopped: <reason>` to today's log, republish the artifact,
and say `on-call buddy stopped: <reason>`.

## Setup (start only)

1. State lives in `~/.claude/oncall/`: `state.json`, a log per day `YYYY-MM-DD.md` and `inv/<id>/` per investigation.
   Start `state.json` as `{"job_id":null,"tabs":{},"incidents":[],"sessions":[],"artifact":null}` if it doesn't exist.
2. **Pick up from the last session.** Find the artifact: `state.artifact.slug`, else `list_artifacts` with query
   `On-call buddy` (take the one titled exactly that). `read_artifact` it and parse the `#oncall-state` JSON (`<\/` back
   to `</`). If its `last_tick` is newer than the local one, it wins: write it to `state.json`. None found: it is
   created at the end of this start's tick. Then:
   - `gap_min` = minutes from `last_tick` to now (null when there is none). Append
     `{"started": <now ISO>, "gap_min": n}` to `state.sessions`, clear `state.stopped`, set `browser_fail_streak` to 0,
     and append `HH:MM buddy started (gap <n> min since the last tick)` to today's log.
   - Tell Marco the last tick, the gap and the open incidents (status, PR, ticket) in two or three lines.
3. `browser_status`. If chrome-relay isn't connected, say so and stop.
4. Open both tabs (below, "Tabs"). Save their ids in `state.tabs`.
5. **Catch up on the gap**, when `gap_min` is over 20: Grafana `__oncall.gap("<FROM>", "END")` with `FROM` the later of
   `last_tick` and now minus 24 h, then `read()` like a tick (it answers `{transitions, apps}`: each app's worst
   `p95_ms`, `pct5xx`, `restarts_5m`, and mycelium's `replicas`, with the time). Write one `gap:` line in the start
   report. An incident (key as in "Decide") is: a Website rule that reached `Alerting`, mycelium restarts above 0, or an
   app's `pct5xx` over its incident limit. Skip a key already in `state.incidents` with `last_seen` inside the gap. Each
   new one starts an investigation, so it gets its ticket and RCA report like any other.
6. `rex ls`: save the id of the `oncall` row as `state.rex_session`. If there is none, use the session holding
   `$REX_BLOCK`.
7. If `state.job_id` is set and `CronList` still shows it, keep it. Otherwise `CronCreate` with cron `*/10 8-17 * * 1-5`
   (weekdays 08:00–17:50, the machine's local time, UTC-3), prompt `/oncall-buddy tick`, recurring. Save the id in
   `state.job_id`. Tell Marco the first run time, and that the job lives only in this Claude session: after a restart he
   runs `/oncall-buddy` again.

## Tabs

| Tab     | Open (`browser_open`, `active: false`)                    | Then                                           |
| ------- | --------------------------------------------------------- | ---------------------------------------------- |
| Grafana | `https://grafana.corp.mongodb.com/api/health`             | Evaluate the whole of `scripts/grafana.js`.    |
| Splunk  | `https://mongodb.splunkcloud.com/en-US/app/search/search` | `sleep 6` (SSO), evaluate `scripts/splunk.js`. |

Both answer `installed v5`. Splunk answering `NO CSRF COOKIE` means SSO hasn't finished: wait 5 s and evaluate again.

At the start of each tick, a tab needs reopening when `browser_evaluate` says `No tab with id`, `Detached`, or
`Another debugger is already attached` (close that tab first), or when `window.__oncall?.v` isn't `5` (reinstall the
script without reopening). Save a new id in `state.tabs`. Tabs get closed under the buddy now and then; reopening is
routine, mention it in the report only if it fails.

## Tick

**Browser streak.** A tick has a browser failure when chrome-relay isn't connected, a tab can't be reopened or its
script won't install, or Splunk still answers `NO CSRF COOKIE` after a reopen and two retries (SSO never finished). Each
such tick adds 1 to `state.browser_fail_streak`; a tick with both tabs working sets it to 0. At 3 in a row the day is
over: Stop (above) with reason `browser gone for 3 ticks`, and `PushNotification` the same words.

Times are UTC. `END` is now, rounded down to the minute, as ISO (`2026-12-17T19:17:00Z`). The scripts check the 15
minutes before `END` against the same 15 minutes 7, 14 and 21 days earlier (the median), which keeps one odd week from
raising a false incident.

1. **Start** (two calls):
   - Grafana: `__oncall.start("END")`. It rotates the Grafana session token first (it expires otherwise), reads the
     alerts firing now from Alertmanager, the alert transitions in the window, and health for all four apps.
   - Splunk: `__oncall.start("END", {"<incident id>": "<verify SPL>", …})`, with the contents of `inv/<id>/verify.spl`
     for each incident in `verifying` (an empty object when there is none).
2. `sleep 15`, then `__oncall.read()` in each tab. Repeat (`sleep 10`) while it answers `running…`, at most 4 times;
   then that check has failed (rule 6).
3. **Email, first tick of each hour only** (minute 0–9): Glean `MongoDB Atlas alert`, `app: "gmailnative"`, `after` =
   yesterday, `sort_by_recency: true`, `num_results: 5`. Keep emails updated after `state.last_email_check`, then set it
   to now. Grafana alert emails repeat what Alertmanager already shows; don't search for them.
4. **PRs**: for each incident with a `pr`, `gh pr view <url> --json state,isDraft,title,mergedAt`.
5. **Decide**, **update incidents**, **report** (below).

### What the scripts return

Grafana `read()`: `firing` (one line per alert), `transitions` (`HH:MM rule workload Prev>Next`; `Normal>Pending` is
about to fire), and per app `pct5xx`, `flags` and `m` (each metric's window `avg`/`max`, baseline `base`, ratio `x`).
The flags apply these rules:

| App           | `incident:` when                                                                                                           | `watch:` when                                                          |
| ------------- | -------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| mycelium-prod | 5xx above 2% of requests; p95 above 3000 ms and 3× base; any restart; replicas at the HPA max 60; DC above 1/s and 3× base | –                                                                      |
| careers, blog | 5xx above 2% of requests                                                                                                   | p95 above 3000 ms and 3× base; restarts (not blog: its OOMs are noise) |
| mongodbcom    | 5xx above 3% of requests (1–2% 500s are its background)                                                                    | p95 above 3000 ms and 3× base; restarts                                |

Splunk `read()`, all four apps: `istio` (per app `total`, `s5xx`, `dc`, `uc_uf`), `flagged` (`<app>: <message>` lines
that are new or at least 5× base, with 50+ lines), `top` (the rest above 20 lines), `verify` (each incident's `bad`
value) and `failed`. mycelium messages are its pino `msg`; careers, blog and mongodbcom log plain text, so their
error-looking lines are grouped with ids and numbers masked. Known noise is filtered by the script's `NOISE` list
(`<app>: <message start>`): when a flagged message turns out to be noise, add it there with a one-line reason.

### Decide

An **incident** is:

- a Grafana rule firing for a website workload (key `rule|workload`);
- an `incident:` flag from the Grafana script (key `<metric>|<app>`, like `5xx|careers`);
- a `flagged` Splunk message (key `<message>|<app>`);
- an Atlas alert email for `mongodbcom-prod` (key `atlas|mongodbcom`).

A `watch:` flag goes in the report as ⚠️ but starts nothing. If it shows on 3 ticks in a row, treat it as an incident.

### Incidents

Each entry in `state.incidents`:
`{key, id, app, first_seen, last_seen, quiet_ticks, status, block_id, ticket, pr, report, verify_ok, reported}`.
`verify_ok` counts the ticks in a row where `verify` read `bad` = 0; any other value sets it back to 0.

A new key starts an investigation (below) if fewer than 2 are `investigating`; otherwise its status is `queued`. A key
already open updates `last_seen` and sets `quiet_ticks` to 0. Every open incident without a signal this tick gets
`quiet_ticks + 1`.

| Status                                   | Moves on when                                                                                                                                                                              |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `queued`                                 | a slot frees: start its investigation.                                                                                                                                                     |
| `investigating`                          | `inv/<id>/findings.md` exists: copy line 1 (`STATUS: …`) and line 2's URL into `report`. No file and the pane is gone from `rex block ls -s <rex_session> --json`: `blocked: pane exited`. |
| `pr-open`                                | `gh` shows the PR merged: `verifying` if `inv/<id>/verify.spl` exists, else `resolved` after 3 quiet ticks. Closed without merging: `canceled`.                                            |
| `verifying`                              | `verify_ok` reaches 3: `resolved`. Still above 0 after 24 h: `blocked: fix not confirmed` (a mycelium fix waits for the next release; say so instead when `origin/main` lacks the merge).  |
| `no-action`, `needs-decision`, `blocked` | 3 quiet ticks: `resolved`.                                                                                                                                                                 |
| `resolved`, `canceled`                   | final. Close its pane with `rex block close <block_id>` and any tab left in `inv/<id>/tabs.txt`.                                                                                           |

When an incident first reaches `pr-open`, `needs-decision` or `blocked`, call `PushNotification`
(`on-call: <status> for <key>`, with the PR link if any, and the RCA report link) and set `reported`. GitHub can't
request Marco's review on his own PR, so this and the report are how he is asked. While a PR is open and its title still
says `WEBST-TBD` (ticket creation failed), the report says "needs a WEBST ticket before review".

### Report

Print this, at most 10 lines, append it to `~/.claude/oncall/<today>.md` and set `state.last_tick`. Then republish the
artifact (next section).

```text
HH:MM UTC  ✅ quiet | ⚠️ watching <what> | 🔴 <N> incident(s)
mycelium-prod  <req_s avg> req/s (<x>×) · p95 <avg> ms (<x>×) · 5xx <pct>% · pods <replicas> · restarts <n>
others: careers <pct>% 5xx · blog … · mongodbcom …          (only when one has a flag or a flagged message)
alerts: none firing | <rule> on <workload> since HH:MM, …
logs: no new errors | <app>: "<msg>" <count> (base <n>), …
email: none new | <subject> HH:MM                           (hourly ticks only)
incidents: <id> <status> [WEBST-N] [PR #n draft] [RCA <url>] [verify bad=<n>], …
```

Lead with `🔴 Fix PR opened (draft): <url>` when a PR first opened this tick, and `📄 RCA report: <url>` when an
investigation finished this tick. On a tick with nothing open and nothing new, print only the first two lines.

### Artifact

After each tick's report (and after a Stop), run
`python3 ~/.claude/skills/oncall-buddy/scripts/render.py <scratchpad>/oncall-index.html`, then `publish_files` with
`{as: "index.html", path: "<scratchpad>/oncall-index.html"}` (publish_files may not read `~/.claude/oncall`):

- `state.artifact` set: `slug` and `base_version` = `state.artifact.version`, label `HH:MM UTC tick`. On a version
  conflict, `get_artifact`, take its version and retry once.
- Not set: create it with title `On-call buddy`, icon `pulse`.

Save `{slug, version, url}` in `state.artifact`. If publishing fails, say `artifact: failed (<error>)` in the report;
`state.json` and the logs stay correct and the next tick publishes again.

## Starting an investigation

1. Id: `<YYYYMMDD-HHMM>-<short-slug>`, like `20261217-1410-p95-mycelium`.
2. **Ticket first**, under the On-Call epic WEBST-5610. `jira_create_issue`: project `WEBST`, type `Story`, summary
   `[rca] <app>: <what happened, a few words>`, priority `Critical - P2`, labels `cms-platform-and-capabilities`,
   `cms-platform-enhancement`, `cms-rtb`, custom field `Story Points` 1 (retry without it if refused), and this
   description (Jira wiki markup):

   ```text
   {*}DRI{*}: [~marco.souza@mongodb.com]
   {*}Solution Architect{*}: [~marco.souza@mongodb.com]



   *Description*

   On-call buddy incident <key>, first seen <YYYY-MM-DD HH:MM> UTC. <the tick's numbers, alert rows or log lines>



   {*}Definition of Work{*}:
    * RCA report published and linked here
    * Root cause confirmed, or the open question written down
    * Fix PR merged and confirmed in prod, or the decision handed to the DRI



   {*}References{*}:
    * [On-call buddy|<state.artifact.url>]
   ```

   Then `jira_set_epic` with `WEBST-5610`. Save the key as the incident's `ticket`. If creating it fails, say
   `ticket: failed (<error>)` in the report, leave `ticket` null and start the investigation anyway; it then uses
   `WEBST-TBD`. A queued incident gets its ticket when its investigation starts.

3. Write `~/.claude/oncall/inv/<id>/brief.md` from the template, with the key, the ticket (`WEBST-TBD` if none), the
   window (first seen minus 20 min to now), the numbers and lines from this tick, and the buddy's two tab ids from
   `state.tabs`.
4. Open its pane in the background, from the mycelium folder (other repos may not be trusted by Claude):

   ```sh
   rex run -s "<rex_session>" --label "inv-<id>" --focus=false -c /Users/marco/w/mongodb/mycelium \
     --json -- sh -c 'exec claude -n "inv-<id>" --permission-mode auto "$(cat ~/.claude/oncall/inv/<id>/brief.md)"'
   ```

   Save `.block_ids[0]` as `block_id`; status `investigating`.

| App        | `<repo>`                                         | `<base>`                                          |
| ---------- | ------------------------------------------------ | ------------------------------------------------- |
| mycelium   | `/Users/marco/w/mongodb/mycelium`                | `develop`                                         |
| careers    | `/Users/marco/w/mongodb/mongodbcom-node-careers` | `master`                                          |
| blog       | `/Users/marco/w/mongodb/mongodbcom-node-blog`    | `master`                                          |
| mongodbcom | `/Users/marco/w/mongodb/mongodbcom-node`         | check `git symbolic-ref refs/remotes/origin/HEAD` |

```text
You are investigating a production incident on mongodb.com for Marco's on-call buddy.

Incident: <key>, first seen <HH:MM UTC>. Ticket: <WEBST-N>.
Window: <start ISO> → <end ISO>. Baseline: the same hours 7, 14 and 21 days earlier.

What triggered it:
<the numbers, alert rows and log lines from the tick>

Code: <repo> (base branch <base>). Its local checkout may be on another branch: don't touch it.

1. Invoke the mycelium-rca skill for this window and workload and follow all of it, upstream checks included
   (status_check.py and the alert emails). Write its notes and files to ~/.claude/oncall/inv/<id>/ instead of the
   scratchpad. Build its full RCA report (impact, detection and response, timeline, 5 whys, fixes per chain), save
   it as ~/.claude/oncall/inv/<id>/report.html, open it in your own browser tab to check it renders, and publish it
   as an artifact (it stays private to Marco).
2. If a code change fixes a confirmed or likely root cause:
   - In <repo>: `git fetch origin <base>`, then
     `git worktree add ../<repo name>-inv-<id> -b fix/oncall-<id> origin/<base>`. Work only in that worktree.
     In mycelium, if `npm ci` fails with E401, invoke the mycelium-npm-install skill.
   - Make the smallest fix, with the minimal test edits it needs. Run the repo's lint and the touched tests.
   - Push the branch and open a DRAFT PR: `gh pr create --draft --base <base>`, title
     `[fix][<WEBST-N>] <summary>`. Body: the ticket link, the findings, the evidence and how it was tested. Marco
     decides when it is ready.
3. Write ~/.claude/oncall/inv/<id>/verify.spl: one Splunk search over the user-visible symptom, scoped to the app, that
   returns a single row with a field `bad`, 0 when the incident is over. The buddy runs it every tick over the last 15
   minutes until it reads 0 three times. Example:
     index=website-prod sourcetype="kube:container:istio-proxy" pod::careers* "inbound|" " 503 " | stats count as bad
   Skip it only when no log shows the symptom.
4. Config, infra or a choice between fixes: no PR; write the options in findings.md.
5. Write ~/.claude/oncall/inv/<id>/findings.md last. Line 1 is exactly one of:
   STATUS: no-action
   STATUS: needs-decision
   STATUS: pr-open <url>
   STATUS: blocked <why>
   Line 2 is exactly `REPORT: <artifact url>`.
   Then at most 30 lines: impact, root cause (confirmed / likely / unknown) with evidence files, and fixes.
   After writing it, stop.

Rules:
- Read-only on prod: no kubectl at all, not even get; no Grafana or Splunk edits, no restarts, no silences.
- Corp hosts only through the browser (chrome-relay). Open your own tabs with active: false and append each tab id to
  ~/.claude/oncall/inv/<id>/tabs.txt; close exactly those when done. Every other tab belongs to the buddy
  (<grafana tab id>, <splunk tab id>) or to Marco: never navigate, evaluate in, reuse or close them.
- Send X-Grafana-Org-Id headers; never open Grafana URLs with ?orgId=. If Grafana answers 401 session.token.rotate,
  POST /api/user/auth-tokens/rotate from your Grafana tab and retry.
- Never post to Slack, Jira, email or PR comments. Never merge, never `gh pr ready`, never push to <base>, develop,
  staging, master or main.
- Never rename the Rex session or window you run in: it is the buddy's `oncall` session.
```

## When something goes wrong

| Symptom                                | Do this                                                                       |
| -------------------------------------- | ----------------------------------------------------------------------------- |
| chrome-relay not connected on a tick   | Report `browser: disconnected (<streak>/3)`, run steps 4–5 only.              |
| A tab is gone, detached or stuck       | Reopen it as in "Tabs".                                                       |
| Grafana `rotate` isn't 200             | Reload the Grafana tab once (`browser_navigate` to its URL) and reinstall.    |
| A read stays `running` after 4 tries   | Report the check as failed; the next tick starts fresh.                       |
| `rex run` fails or the session is gone | Report it, mark the incident `queued`, retry next tick.                       |
| `CronList` no longer shows the job     | Claude restarted. Say so; Marco runs `/oncall-buddy` again.                   |
| `gap()` reads `running` after 4 tries  | Report `gap: failed`; the alerts and logs of the next ticks still show.       |
| Splunk job scans for minutes           | Its time range is too wide: one narrow job per range, never OR'd time ranges. |
