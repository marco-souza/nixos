# factory

One job per feature. `factory new "<feature>"` opens a requirements grill, then
agent roles do tech discovery, design, planning, build, review and validation
in a git worktree, and the driver opens a PR. PR comments start a new cycle.
A job the grill settles as `Deliverable: report` (an audit, an analysis, a
filled-in sheet) skips all that: one `reporter` agent does the work and writes
`.factory/jobs/<job>/report.md`, with no PR.

Go, with `github.com/spf13/cobra` and `github.com/yuin/goldmark` as the only
dependencies. The roles and the dashboard are embedded, so the binary runs on
its own from `~/.local/bin/factory`.

## Install

Tools (Go, golangci-lint, lefthook, tailwindcss) are pinned in `mise.toml`.
In this folder:

```sh
mise run install
```

builds a static binary into `$FACTORY_BIN_DIR`, default `~/.local/bin`. To
check an install without touching your own:

```sh
d=$(mktemp -d) && FACTORY_BIN_DIR="$d" mise run install && "$d/factory" --help
```

Keep the real `HOME`, so mise finds its tools and Go its caches.

Roles are embedded: after a role edit, run `mise run install` again.

### Switch-over from the Bun version

After merging, on each host:

1. If `~/.local/bin` is a symlink into the stow package (stow folded it when
   factory was the first package with `.local/bin`), it dangles once the
   launcher is gone and `mkdir -p` in the install task fails. Replace it with a
   real folder: `rm ~/.local/bin && mkdir ~/.local/bin`. On the Mac it is
   already a real folder.
2. Run `mise run install` in this folder.
3. v2 jobs (`job.json` version 2) and old `.factory.json` files are not read:
   finish or discard v2 jobs first, and drop `docs`, `docsCommitType` and
   `roles.*.harness` from `.factory.json`.

## Commands

Every command takes `--repo <path>`, which must be a main checkout: jobs live
there and read its `.factory.json`, so `--repo` refuses a linked worktree.

Lines starting `!` are warnings for whoever relays the output. A running agent
logs a heartbeat every 30 s (`… <job>: <role> running 2m30s, last: <tool>`).

- `factory new "<feature>" [--base <branch> | --stack <PR#>] [--harness claude|pi] [--small | --large]`:
  start a job; prints the first grill question. `--base` starts the job from
  that branch, `--stack` from an open PR's branch; either way its PR targets it
  and the rebase stage rebases onto it. `--harness` runs every role of the job
  on that harness (default: `defaultHarness`). `--small` / `--large` force the
  [workflow](#small-and-large-jobs); without either, the grill decides. Base,
  harness, size and spawner are stored in the job, so they never change under
  a running job
- `factory answer <id> [<text>…]`: answer the pending grill question; prints the next one, or
  starts the driver when the requirements are written
- `factory status [<id>] [--json]`: every job and what it needs; or one job
- `factory logs <id> [<role>] [-f]`: an agent's log (default: the latest)
- `factory approve <id>`: accept the PR, or an escalation, and go on
- `factory feedback <id> [<note>…]`: send new PR comments and a note; new cycle
- `factory unblock <id> <decision>…`: settle what a failed or blocked step
  stopped on: the decision goes to `decision-<k>.md`, the step runs again with
  it, and every later agent reads it. Same cycle and trip. The stuck agent
  resumes its own harness session (claude and pi alike), so it keeps its
  context; with no session to resume it starts fresh
- `factory attach <id> [<window>] [--tty]`: take over an agent in its
  interactive TUI (default: the latest agent, not a subagent). In rex it
  focuses the agent's tab; `--tty` opens the session in this terminal instead.
  While you hold it, the driver neither counts the agent as gone nor retries
  it. When you quit, the agent's output is checked: if the job was stopped on
  that failure and the output now passes, the job carries on as after
  `unblock`. It opens a TUI, so a person runs it, not an agent
- `factory spawn <role> [--] <task…>`: for agents only. Run a subagent from
  inside a factory agent and print its answer. In rex it is a split in the
  parent's tab; at most `maxSubagents` run at once. Claude agents get
  `BASH_MAX_TIMEOUT_MS` set to the longest configured timeout, so their Bash
  tool lets the blocking call run that long; the 2 min default stays
- `factory run <id> [--inline]`: (re)start the job's driver in the background
  and return; retries a failed step. `--inline` drives it in this terminal
  instead
- `factory discard <id> [--yes]`: close the PR, delete the branch, its proof
  branch and the worktree, and move the job folder to `.factory/archive/`, so
  the id is free again; asks first, and refuses without `--yes` when there is
  no terminal to ask on
- `factory dashboard [--port <n>]`: serve the dashboard on localhost (port 8000)

## Configuring a repo

Optional `.factory.json` in the repo root, merged over the built-in defaults
(`config.Defaults()`). Objects merge at every depth; arrays, scalars and
`null` replace; unknown keys fail, with the file path in the message. Keys:
`base` (default: origin's default branch), `prTitle`, `setup` (commands run in
a fresh worktree), `hooks` (`prOpened`, `qaUrl`, `qaReady`), `validators`
(`e2e`, `user`, `load`, `capacity`), `roles` (per-role `tier`, `timeoutMin`),
`defaultHarness`, `models`, `timeoutsMin`, `maxTrips`, `maxDiscoveryLoops`,
`qaReadyTimeoutMin`, `qaPollSec`, `spawner` (`auto`, `rex` or `process`;
default `auto`: rex when a rex server is already running) and `maxSubagents`
(default 3, subagents an agent may run at once).

`prTitle` is a PR title template with `{type}` and `{ticket}` (from the
branch and the request) and `{summary}` (the requirements doc's title, then the
summarizer's). An empty placeholder goes with the brackets around it. Unset,
the summarizer titles the PR by the repo's own PR rules.

```json
{
  "prTitle": "[{type}][{ticket}] {summary}",
  "setup": ["npm ci"],
  "validators": ["e2e", "user"],
  "roles": { "builder-frontend": { "tier": "high" } }
}
```

Everything repo-specific comes from the repo's `AGENTS.md` (or `CLAUDE.md`),
which roles read first. It should say:

- how to set up the repo and start the dev server
- the validation commands (tests, build, lint) and how to run the e2e suite
- a `## Blueprint` section (or point to the doc) with the architecture builders follow
- PR rules: title format, commit types, what the PR body needs
- load thresholds, if `load` or `capacity` validators are enabled

## State

In the target repo, under `.factory/` (git-excluded): `.factory/<job>/` is the
job's worktree, and `.factory/jobs/<job>/` holds the job state (`job.json`,
version 3), activity log, agent logs, reviews and `pr.md`. Each job's driver
and agents are background processes (pid files in `run/`, driver output in
`logs/driver.log`). The grill is headless turns, one question each, in
`grill/` (a transcript and the pending question); whoever drives the CLI
relays them to you, so you never leave that chat.

- The job's documents (requirements, tech discovery, design, spec, test plan)
  live in `.factory/jobs/<id>/docs/`. They are never committed or pushed.
- Proof files go to a `factory-proof/<id>` ref that carries only proof files.
- The PR opens at the first build push, not before.
- Each agent run gets its own scratch folder, `run/<role>-<n>.sh.tmp`, as its
  `TMPDIR` (with `PLAYWRIGHT_MCP_OUTPUT_DIR` in it). The run script deletes it
  when the agent exits, because agents can't run `rm -rf`.

`factory new` asks the default harness's low-tier model to name the branch:
the repo's convention if its instructions give one, otherwise
`<type>/<TICKET>/<brief-name>` (`fix/WEB-123/raise-cache-timeout`, or
`fix/raise-cache-timeout` when the request names no ticket), all lowercase but
the ticket key. The job id is the branch without its type
(`web-123-raise-cache-timeout`).

The requirements doc lists the access the job needs (MCP connectors, logins,
CLIs, accounts) under `## Access`. Right after the grill, the `preflight` stage
has the `access-checker` agent try each one, results in `access.md` and in
`factory status <job>`, and stops the job before any PR or long work when one
is missing.

## Rex sessions

With the `rex` spawner, each job gets one rex session, labelled
`factory-<job>`, its ID in `.factory/jobs/<job>/run/rex.session`. The session
has a `driver` tab, one tab per agent, and an agent's subagents as splits in
its tab. A finished agent's tab closes; a failed one stays open, so you can
read it or `factory attach` to it. `factory status <job>` and the dashboard
drawer show `rex factory-<job>`. Only rex saying a session or block is not
found (exit 3) makes it gone; any other rex error (a timeout, a busy server)
leaves the agent alive and fails the start, rather than open a second
session.

The spawner is chosen once, at `factory new` (`spawner: auto` picks rex when
`rex whoami --autostart=false` succeeds, so it never starts a rex server,
else process) and stored in the job, so a job keeps its
spawner whichever terminal later inspects it. A job without one uses the
process spawner: background scripts with logs in `logs/`, as before.

## Small and large jobs

A large job runs the whole pipeline (tech discovery, design, plan, build,
review, validation). A small job (a typo, a one-file fix, a config tweak) takes
the short path: requirements, preflight, build (one `builder-general`), review
(the code lens), build-judge, rebase, human review, approve, finalize. No
design, no validators. `--small` / `--large` on `factory new` force it; the
grill otherwise decides, and no size means large. `factory status` shows
`small` next to the stage.

If the builder or the build-judge finds the change needs design work, it says
`UPSIZE` (`STATUS: UPSIZE` in the builder's notes, `VERDICT: UPSIZE` from the
build-judge). The job becomes large and
goes to tech discovery; the planner then plans the full change on top of what
the builder already did.

## Roles

`roles/*.md`: one prompt per role (`requirements`, `access-checker`, `planner`,
`builder-<specialist>`, `reviewer-<lens>`, `validator-<kind>`, judges, `summarizer`,
`reporter`, …), embedded with `go:embed`. `_common.md` and `_builder.md` are
shared preambles. Role files hold nothing repo-specific.

Claude roles inherit your MCP servers (tickets, Slack, docs), so the grill and
the research roles can read what the request points to; `--permission-mode
auto` gates what they may change.

### Browser roles

Roles with `browser: true` get the Playwright MCP server on both harnesses
(`harness.Playwright`, `npx -y @playwright/mcp@0.0.86 --isolated --headless --allow-unrestricted-file-access`,
so they need node on the PATH; the last flag lets browser roles save
screenshots into the job's proof folder). At spawn time the harness writes the file it
needs into `.factory/jobs/<id>/run/` (mode `0600`, outside the worktree):

- claude: `playwright.mcp.json`, passed with `--mcp-config`.
- pi: `playwright.pi.js`, a generated extension registering the server with
  `exposure: "direct"`, passed with `-e`; the 12 `mcp__playwright__browser_*`
  names are added to `--tools`.

Two notes for pi:

- pi waits only 10 s for `direct` servers before the first prompt, and a cold
  `npx -y` download can take longer. Warm the cache once:
  `npx -y @playwright/mcp@0.0.86 --help`.
- A `playwright` server in `~/.pi/agent/mcp.json` overrides the registered one.
  Keep it out.

Unit tests assert both command lines; the real end-to-end run uses claude only.
Check pi by hand: run a job with `--harness pi`, a browser role should drive a
page, and a doc role should read a doc from the job folder.

## Development

```sh
mise run check   # go mod tidy -diff, golangci-lint fmt --diff, go vet, golangci-lint run, go test -race ./...
mise run demo    # seeded demo dashboard with fake deps, on localhost:8000
mise run css     # rebuild internal/dashboard/static/app.css (tailwind + daisyUI)
```

`lefthook.yml` at the repo root runs fmt and lint on commit and the tests on
push, for this folder's Go files only. Install the hooks with `lefthook install`.

### Tests

stdlib `testing` only: table tests and `reflect.DeepEqual`, no testify. Always
`-race`. The end-to-end suite (`internal/e2e`) builds the fake `claude`/`pi`
agent and `gh` (`internal/testkit/fakeagent`, `fakegh`) once in `TestMain`.
Any package whose tests run git calls `testkit.ClearGitEnv()` first in its
`TestMain`, and `testkit.TempRepo` refuses to start while `GIT_DIR`,
`GIT_WORK_TREE` or `GIT_INDEX_FILE` is set, so a test never touches the real
repo (this matters inside git hooks).

## Conventions

Layout: `cmd/factory` is a thin `main` that calls `os.Exit(cli.Execute(...))`;
everything else is under `internal/`.

- **Dependencies**: cobra and goldmark only. Stdlib first.
- **Dependency injection**: `deps.Deps` (`internal/deps`, built by
  `app.MakeDeps`) holds the runner, spawner, git, gh, roles, clock, logger and
  the path of the factory binary (`Self`). Tests swap them; `CommandFor`
  overrides the agent command line.
- **External commands**: `proc.Runner.Run(ctx, argv, Opts)`. The error means
  only "could not start"; a non-zero exit is in `Result.Code`, turned into an
  error by `proc.Check`.
- **Errors**: typed, matched with `errors.As` in one place each.
  `machine.CommandError` is exit 1 / HTTP 400, `job.LockError` is exit 1 /
  409, anything else exit 1 / 500. Wrap with `%w` and context.
- **Failure reasons**: `proc.ExitError` keeps the last 20 non-empty lines of
  the output. `ui.Headline(reason)` is the first line, for one-line places
  (status table, activity log, notification, PR headline, dashboard card); the
  full text shows in `factory status <id>`, the dashboard drawer, `driver.log`
  and the PR decision block.
- **Persistence**: JSON written to `<file>.tmp` and renamed.
- **Concurrency**: the driver's per-job state is a `run` struct; change it
  only through `update` and read it through `snapshot`. `machine.Route` and
  `Apply` take a `job.Job` by value and work on a `Clone()`.
- **Processes**: each agent script runs in its own session (`Setsid`), is
  reaped by `go cmd.Wait()`, and is killed by process group. Files that use
  those calls carry `//go:build unix`.
- **Signals**: the CLI and `run --here` keep Go's defaults; only `dashboard`
  shuts down gracefully, `spawn` turns SIGINT, SIGTERM and SIGHUP into a
  cancelled wait that kills its child, and `proc.RunTTY` (`attach` in this
  terminal) leaves Ctrl-C, Ctrl-\ and a hangup to the program it runs.
- **Output**: human lines go to injected writers through `ui.Paint` or
  `ui.PaintTo`. Color has one rule, `tail.UseColor(w)`: `NO_COLOR` and
  `FORCE_COLOR`, else whether `w` is a terminal. No `slog`.
- **Dashboard**: `html/template`, htmx, Tailwind and daisyUI, vendored and
  pinned; Markdown through goldmark: raw HTML shows as escaped text, and a
  link whose destination isn't http(s), `mailto:`, relative or `#` shows as
  its label, and an email address is a `mailto:` link.
  A link's destination is judged after goldmark resolves its escapes and
  entities, and every link opens in a new tab.
  A polled fragment carries a `sig`, a hash of the data it shows, and the
  same `sig` gets a 204, so htmx swaps nothing and focus and scroll stay.
  Every focusable control in a polled region has an id unique in the page,
  so htmx restores focus after a swap. A poll list swaps its children, never
  its scroller. Small labels such as verdict chips are daisyUI badges.
  The board is laid out like Fizzy: Needs you in the middle, never shut,
  Discarded to its left like Fizzy's Not Now, and the pipeline lanes and Done
  to its right, all pills, one open at a time.
  The open one is the `lane` cookie, which the server reads, so a poll
  renders it. The new-job card tops Needs you and opens a dialog that starts
  `factory new` through `Spawner.Detach`, with its output in `.factory/new/`,
  shown as a starting card until its job is on the board. A card's stamp is
  the last stage line of its `activity.log`.
