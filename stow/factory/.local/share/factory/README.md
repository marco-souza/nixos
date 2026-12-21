# factory

One job per feature. `factory new "<feature>"` grills and confirms the
requirements in the originating chat, then automatically routes PR jobs to a
short or long circuit. New jobs run in a labelled Rex session (`factory-<id>-<repo-hash>`):
Rex hosts the driver and its workers, while Go owns durable state, checkpoints
and GitHub effects. Short jobs use one implementation agent and open a ready
PR only after evidence and checks pass. Long jobs use one discovery/design/
planning lead, open a draft at the first reviewable push, then require
independent review and deeper validation before requesting human review.
Feedback is explicit and queues durably while a job runs. Reports retain their
reporter workflow and never create a PR. Factory never merges a PR.

Go, with `github.com/spf13/cobra` as its only direct dependency. Role prompts
are embedded, so the binary runs on its own from `~/.local/bin/factory`. The
web dashboard is retired; Rex is the job console.

## Install

Tools (Go, golangci-lint and lefthook) are pinned in `mise.toml`.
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

- `factory new "<feature>" [--base <branch> | --stack <PR#>] [--harness claude|pi]`:
  start a job; prints the first grill question. `--base` starts the job from
  that branch, `--stack` from an open PR's branch; either way its PR targets it
  and the rebase stage rebases onto it. `--harness` runs every role of the job
  on that harness (default: `defaultHarness`). Base and harness are stored in
  the job, so they never change under a running job
- `factory answer <id> [<text>…]`: answer the pending grill question; prints the next one, or
  starts the driver when the requirements are written
- `factory status [<id>] [--json]`: every job and what it needs; or one job
- `factory logs <id> [<role>] [-f]`: an agent's log (default: the latest)
- `factory approve <id>`: mark human review complete without merging, or
  continue past an escalation
- `factory feedback <id> [<note>…]`: explicitly send new PR comments and a
  note; queue it if the driver is running
- `factory unblock <id> <decision>…`: settle what a failed or blocked step
  stopped on: the decision goes to `decision-<k>.md`, the step runs again with
  it, and every later agent reads it. Same cycle and trip
- `factory run <id> [--inline]`: retry a failed step or reopen a paused job
  at its last checkpoint; `--inline` drives it in this terminal
- `factory discard <id> [--yes]`: confirm, stop the Rex session, remove worker
  and job worktrees, close the PR, delete its branches, and archive the job

## Rex job console

New jobs create a `factory-<id>-<repo-hash>` Rex session after the chat
grill. One job window holds the driver and worker panes; driver output shows
checkpoints and next actions, while worker panes show live output. Logs remain
available through `factory logs`; `factory status`
lists jobs and their route reason. Use the Rex session picker to reopen a job
session, or run `factory run <id>` to recreate a session closed while work was
running. A missing session is treated as a pause; a Rex timeout or connection
error is not.

The Rex command palette includes Factory actions for listing jobs, reopening,
status, worker logs, approval, explicit feedback, retry, unblock and confirmed
discard. The discard action asks for confirmation before closing the PR or
removing work.

## Configuring a repo

Optional `.factory.json` in the repo root, merged over the built-in defaults
(`config.Defaults()`). Objects merge at every depth; arrays, scalars and
`null` replace; unknown keys fail, with the file path in the message. Keys:
`base` (default: origin's default branch), `prTitle`, `setup` (commands run in
a fresh worktree), `hooks` (`prOpened`, `qaUrl`, `qaReady`), `validators`
(`e2e`, `user`, `load`, `capacity`), `roles` (per-role `tier`, `timeoutMin`),
`defaultHarness`, `models`, `timeoutsMin`, `maxTrips`, `maxDiscoveryLoops`,
`qaReadyTimeoutMin`, `qaPollSec`.

`prTitle` is a PR title template with `{type}` and `{ticket}` (from the
branch and the request) and `{summary}` (the confirmed requirements title on
Short, then the long-circuit summarizer's). An empty placeholder goes with the
brackets around it. Unset, the summarizer follows the repo's PR rules.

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
version 3), activity log, worker logs, reviews and `pr.md`. New jobs store the
circuit, route reason and Rex host in that v3 document; older v3 jobs without
those optional fields remain readable and use the process host. The grill is
headless turns, one question each, in `grill/` (a transcript and the pending
question); whoever drives the CLI relays them to you, so you never leave that
chat. A job's Rex session is labelled `factory-<id>-<repo-hash>`; its driver and workers
run in labelled windows with explicit Rex resource IDs persisted under
`run/`.

- The job's documents (requirements, gateway route, tech discovery, design,
  spec and test plan)
  live in `.factory/jobs/<id>/docs/`. They are never committed or pushed.
- Proof files go to a `factory-proof/<id>` ref that carries only proof files.
- A short PR opens ready only after the implementation evidence and required
  checks pass; it never opens an early draft.
- A long PR opens as a draft at its first reviewable push, and stays draft
  until review, evidence, checks and validation all pass.
- Feedback sent during a run is stored in `feedback-queue/` and applied once
  at the next safe checkpoint. Comments alone never alter the job.
- Closing the job's Rex session stops its driver and workers. `factory run`
  reopens a missing session and resumes from saved state; Rex connection errors
  are not treated as confirmed closure.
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

## Roles

`roles/*.md` are embedded with `go:embed`. New PR jobs use `gateway` and then
one of two circuits: `builder-general` for short work, or `lead`,
`builder-<specialist>`, reviewers and validators for long work. `_common.md`
and `_builder.md` are shared preambles. Older role prompts remain for saved
v3 jobs already in the legacy pipeline. Role files hold nothing repo-specific.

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

- **Dependencies**: cobra only. Stdlib first.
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
  the output. `ui.Headline(reason)` is the first line in one-line places
  (status table, activity log, notification and PR headline); full text shows
  in `factory status <id>`, the Rex driver log and the PR decision block.
- **Persistence**: JSON written to `<file>.tmp` and renamed.
- **Concurrency**: the driver's per-job state is a `run` struct; change it
  only through `update` and read it through `snapshot`. `machine.Route` and
  `Apply` take a `job.Job` by value and work on a `Clone()`.
- **Processes**: legacy jobs use process groups; new jobs use explicit Rex
  session and block IDs. Rex errors are treated as unknown, never as proof a
  worker or session closed. Files using Unix process groups carry
  `//go:build unix`.
- **Signals**: the CLI and `run --here` keep Go's defaults.
- **Output**: human lines go to injected writers through `ui.Paint` or
  `ui.PaintTo`. Color has one rule, `tail.UseColor(w)`: `NO_COLOR` and
  `FORCE_COLOR`, else whether `w` is a terminal. No `slog`.
