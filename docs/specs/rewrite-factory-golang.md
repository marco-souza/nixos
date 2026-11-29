# Spec: Rewrite the factory CLI in Go

> Request: rebuild the factory cli into golang, with best practices and using the latest go version (already installed)
>
> Install lefthook, formating and linting tools, use mise to manage dependencies

## Context

The factory today is Bun + TypeScript in `stow/factory/.local/share/factory/`
(the module folder), launched by `stow/factory/.local/bin/factory`. The
reference behaviour is `origin/main` at `f7fb2cf`. This branch starts at
`f0be919` plus docs commits, so its copy of `stow/factory` is stale: it has
`attach` and lacks `answer`, `unblock` and the headless grill. T1 merges
`origin/main` first, and every later task ports from the merged tree (or
`git show origin/main:<path>`), never from `f0be919`.

Paths below that start with `cmd/`, `internal/`, `roles/` or name a module
file (`go.mod`, `mise.toml`, `.golangci.yml`, `assets.go`, `README.md` in a
task's module list) are relative to the module folder. Repo-root files are
named as such. Reference TS files are under the module folder's `src/`.

The design (`docs/design-docs/rewrite-factory-golang.md`) is the plan to
build. Each task names the design sections it builds. Its "Decided without
asking" list is settled for this spec. In short:

- Each TS module maps to a Go package (design §2). Everything the binary
  needs (roles, dashboard assets, config defaults, the Playwright server) is
  compiled in with `go:embed` or Go values (§1).
- Cross-cutting patterns are in design §3. The repo has no Go code and
  `AGENTS.md` has no `## Blueprint`, so those patterns are new, chosen in the
  design. T9 records them in the package `README.md` and points `AGENTS.md`
  at them.
- Job docs live at `<jobDir>/docs/<kind>.md` and are never committed or
  pushed. The draft PR opens at the first build push. The proof ref is pushed
  with `--no-verify` (§4).
- The harness is chosen per job with `--harness` (§4). Browser roles get
  Playwright on both harnesses (§6).
- Config is `.factory.json`, deep-merged over the defaults as raw JSON, then
  strictly decoded. State is `job.json` v3 (§7, Data).
- The dashboard is server-rendered: `html/template`, htmx 2, Tailwind 4,
  daisyUI 5, plus a small `app.js` (§9, API, UI).
- Toolchain and tests are in §10. Docs and skills are in §11.

Three corrections to the design, found while planning:

- `app` imports `driver` (`app.New` calls `driver.GrillTurn`), and `driver`
  needs `Deps`. Go forbids that cycle, so the `Deps` struct lives in a leaf
  package `internal/deps`. `app.MakeDeps` still builds the real set.
- `lefthook run` installs the git hooks unless it gets `--no-auto-install`
  (`lefthook run --help`, lefthook 2.2.3). Every `lefthook run` in this spec
  carries `--no-auto-install`, and `AGENTS.md` says so (T9). Nobody but
  Marco installs the hooks.
- Design §9 says goldmark "drops raw HTML and dangerous URLs by default",
  and its "Decided without asking" says goldmark's safe defaults replace
  `safeUrl`/`safeHref`. They don't do what those did. goldmark deletes raw
  HTML (it writes `<!-- raw HTML omitted -->`) and keeps an unsafe link as
  `<a href="">`. The reference escaped all text and rendered an unsafe link
  as its label (`dashboard.html:527-568`), and tech discovery Risk 11 says
  the server renderer must do the same. So raw HTML shows as escaped text,
  and a link that `safeHref` would refuse renders as its label. goldmark
  stays the renderer (trip-4 validation judge, finding 1; T19).

Agents never run `./stow.sh`, `make switch|boot|mac|update|hardware`,
`lefthook install`, or `mise run install` without `FACTORY_BIN_DIR` set to a
temp folder (`AGENTS.md` "Setup", design §10).

Revision, trip 2: T1 to T10 are built (`af96d08`..`24bc230`). The TS files
are gone from the branch, so read the reference with
`git show f7fb2cf:stow/factory/.local/share/factory/<path>` (for the
dashboard, `dashboard.html`). The build judge (`trip-1/build-judge.md` in the
job folder) sent the branch back with 14 findings and no product question,
so the requirements and design stand. T11 to T13 fix the findings on the Go
code as it is now and retake the stale proof.

Revision, trip 3: T11 to T13 are built (`12bd145`..`c1c4fbd`). The build
judge (`trip-2/build-judge.md` in the job folder) sent the branch back with
5 findings and no product question, so the requirements and design stand.
Two of T12's fixes caused regressions: the `data-job` on the drawer root
makes `scan()` fire false toasts and notifications, and both 2 s polls
replace unchanged regions, which drops focus and scroll. Two tests are
weaker than their criteria, the verdict chips are a second pill style next
to daisyUI's `badge`, and the proof of criteria 15 to 17 is incomplete and
shows the false toasts. T14 and T15 fix the code as it is now. T16 retakes
the dashboard proof. Criteria 15, 16, 17, 25 and 27 change; no number
moves.

Revision, trip 4: T14 and T15 are built (`c5bfa9e`, `8d64700`), and T16
took the dashboard proof. The build judge (`trip-3/build-judge.md` in the
job folder) sent the branch back with 3 findings and no product question,
so the requirements and design stand. The drawer's `sig` hashes the card's
ages (`internal/dashboard/handlers.go:172,183`,
`internal/dashboard/view.go:263,302-303`), so for a minute after any write
to the open job a drawer poll answers 200 with nothing changed. The first
page render's `<title>` has no "(N)" count, and a 204 board poll no longer
adds it (`internal/dashboard/templates/page.html:7`). The reference's
`revealPick` was dropped, so "Read why" at 390 px opens Trips with the
picked file out of sight. T17 fixes the code as it is now. T18 retakes the
proof of criteria 15 and 16, which change; no number moves.

Revision, trip 5: T17 is built (`5e2080c`), T18 took its proof, and the job
reached validation. The validation judge (`trip-4/validation-judge.md` in
the job folder) failed it on three parity gaps and asked no product
question, so the requirements and design stand, apart from the Markdown
correction above:

- rendered Markdown deletes raw HTML and keeps a `javascript:` link as a
  live `<a href="">` (`internal/dashboard/markdown.go:79-88`);
- the drawer forgets a tab's pick when you switch tabs, and always opens on
  Timeline (`internal/dashboard/templates/drawer.html:37`,
  `internal/dashboard/templates/job.html:4,46`);
- an action that can't reach the server fails with no message
  (`internal/dashboard/static/app.js:111-117`).

T19 fixes all three on the code as it is now and takes their proof.
Criterion 14 changes. Criteria 29, 30 and 31 are new; no number moves.

Revision, trip 6: T19 is built (`7261d92`) with its proof. The build judge
(`trip-5/build-judge.md` in the job folder) sent the branch back with 3
findings and no product question, so the requirements and design stand:

- `safeHref` checks a link's raw destination, but goldmark resolves
  backslash escapes and entity references only when it writes the href
  (`util.URLEscape(dest, true)` in `renderLink`). So
  `[a](/&#x2F;evil.example/x)` renders a live `<a href="//evil.example/x">`
  (`internal/dashboard/markdown.go:45`);
- only `[text](http…)` links get `target="_blank"`. A bare URL, an `<…>`
  autolink and a relative file link open in the dashboard's own tab, which
  throws away the board and the drawer (`markdown.go:50-57`). The reference
  opened every rendered link in a new tab (`dashboard.html:562,566`);
- criterion 30's proof lacks the "before" shot, and its second job has no
  trips.

T20 fixes the code as it is now and takes the stale and missing proof.
Criteria 14, 29 and 30 change; no number moves.

Revision, cycle 2: T20 is built (`21d1ed5`) with its proof. The trip-6
build judge (`trip-6/build-judge.md` in the job folder) found nothing to fix
and escalated two questions on T19's `[behaviour]` assumptions. The human's
feedback (`feedback-1.md`) reads "mailto link on top of the text". That
answers question 1 with its option "Link them as `mailto:`: allow `mailto:`
in `safeHref` and add a test case": an email address in a rendered doc is a
`mailto:` link over its text, where T19 made it plain text
(`internal/dashboard/markdown.go:58`). This adds to the reference's
features, so requirement 7, the requirements' Decisions and design §9 now
say so. The feedback leaves question 2 alone, so its assumption stays. T21
builds the change and takes its proof. Criterion 14 changes, and criterion
32 is new; no number moves.

Revision, cycle 3: T21 is built (`97189f2`) with its proof, and cycle 2
passed the reviews, the build judge and validation. The human's PR review
(`feedback-2.md`) calls the branch mergeable, lists five things worth
fixing, and ends "Fix them all!":

1. `docs/` holds this job's own generated docs, about 5.1k lines, and main
   has no `docs/`. They come from the TS factory driving this job, which
   commits each doc it writes (`commitDoc`, `stages.ts:100-110` on
   `origin/main`). The Go factory keeps docs in the job folder (requirement
   8, `internal/job/paths.go`). The human asks to drop them from the PR.
   That overrides design Risk 15 ("No task touches them"), so the
   requirements and design are amended.
2. `internal/git/git.go` has no tests, though it force-pushes, deletes
   branches and rebases.
3. `remoteGone` (`internal/git/git.go:20`) also matches `not found`. A
   `Repository not found` from origin then counts as a branch already gone,
   and `DeleteBranch` reports success.
4. `Rebase` (`git.go:121-139`) calls every non-zero exit a conflict, so a
   dirty tree or a missing ref aborts and starts the resolver, instead of
   stopping the job with git's message.
5. `factoryOnly` (`git.go:33-47`) lets any `factory-proof/` branch through
   with no comment on why.

T22 fixes 2 to 5 on the Go code as it is now. T23 then drops the docs from
the branch's index and keeps the worktree copies, which the TS factory and
every later role read. Requirement 19 changes, and 20 and 21 are new.
Criteria 33 to 37 are new; no number moves.

Revision, cycle 4: T22 (`06989de`) and T23 (`5169a6d`) are built with
their proof. Before a build judge ran, the human sent `feedback-3.md`. The
trip-8 product review (`trip-8/review-product.md` in the job folder) had
found `a424056 fix: give doc-revising roles the edit tool`, a commit no
task made, which gives five doc roles the `edit` tool and so breaks
criterion 23, and asked whether it ships. The feedback answers that and
widens the scope: PR #5 (`enh/factory-role-permissions`, one commit
`8f48079` on top of `f7fb2cf`, open, not merged) holds changes the Go
rewrite must carry:

1. Every role gets the edit tool. On this branch the six builders,
   `resolver` and the five roles from `a424056` have it. The other 15 roles
   still have `tools: [read, grep, glob, bash, write]` (each file's line 4).
2. Each role run gets its own scratch folder, which the run script creates,
   exports as `TMPDIR` and `PLAYWRIGHT_MCP_OUTPUT_DIR=<it>/playwright`, and
   deletes after the run, keeping the agent's exit code. Agents can't
   delete it themselves: the machine's managed policy denies `rm -rf`.
   PR #5 does it in the TS `writeRunScript` (`src/spawn.ts`). Here the run
   script is `proc.WriteRunScript` (`internal/proc/script.go:40-61`). Both
   spawners call it (`internal/proc/spawn.go:79`, `script.go:72`), so
   agents and the grill get the folder alike.
3. `roles/_common.md` tells roles to put scratch work in `$TMPDIR` without
   cleaning it up, that `rm -rf` is blocked, to change files with the edit
   tool, and to stop their servers with `kill <pid>`. Today it says "use
   the system temp folder for scratch work" (`roles/_common.md:87-88`).
4. The Playwright MCP server runs with `--allow-unrestricted-file-access`,
   so browser roles can save screenshots into the job's proof folder. PR #5
   changes `mcp/playwright.json`; here the one source is
   `harness.Playwright` (`internal/harness/playwright.go:16-23`).

T9 removed `src/spawn.ts` and `mcp/playwright.json`, so PR #5's commit
can't be merged or cherry-picked. T24 ports items 2 and 4 to Go. T25 brings
the roles to PR #5's text word for word, so they then differ from
`8f48079` only in `_common.md`'s `Docs` line. If PR #5 merges into main
before this branch is rebased, the rebase meets the same role lines on both
sides, and `src/spawn.ts` and `mcp/playwright.json` changed on main but
deleted here. The resolution keeps them deleted, since this branch carries
their changes in Go.

The TS factory commits the spec, requirements and design again after this
planning run (`commitDoc`, `stages.ts:99-104` on `origin/main`), as it did
in `65daccc`. T25 drops them from the index again, as T23 did.

Requirements 1, 6 and 18 change, and 22 is new. The requirements doc
(requirements 1, 6 and 18, the new 20, and Decisions) and the design
(sections 4, 6 and 11) are amended. Criteria 5, 23 and 37 change, and 38
and 39 are new; no number moves.

## Requirements

1. The branch contains `origin/main` at `f7fb2cf` (T1 merges it; the later
   rebase stage may rebase onto a newer main). Behaviour is ported from that
   commit, plus PR #5's changes (requirement 22).
2. `stow/factory/.local/share/factory/` is a Go 1.27.4 module whose CLI is
   built with cobra. Its only Go dependencies are cobra and goldmark.
3. No TypeScript, Bun tests, `package.json`, `bun.lock`, `tsconfig.json` or
   Bun launcher is left in `stow/factory`.
4. Every capability of the reference stays:
   - the commands `new`, `status`, `logs`, `approve`, `feedback`, `answer`,
     `unblock`, `run`, `discard`, `dashboard`, and the hidden `tail` and
     `run --here`
   - the headless grill, both harnesses, every role, `pr` and `report`
     deliverables
   - the hooks `prOpened`, `qaUrl` and `qaReady`
   - desktop notifications on macOS and Linux, and the dashboard
5. The harness is chosen once per job with `factory new --harness claude|pi`.
   The config's `defaultHarness` (`claude`) applies when the flag is not
   given. Every role of the job runs on that harness, browser roles
   included. Per-role harness overrides are gone.
6. Browser roles get the isolated, headless Playwright MCP server on both
   harnesses, run with `--allow-unrestricted-file-access` (`feedback-3.md`).
7. The dashboard is rebuilt with Go templates, htmx, Tailwind and daisyUI.
   It has the same features as today's `dashboard.html` and a new look,
   plus one addition the human asked for (`feedback-1.md`): an email
   address in a rendered doc is a `mailto:` link over its text. It is
   served on `localhost` with no auth, behind the Host, Origin and
   `X-Factory` guards and a strict CSP.
8. Job docs stay in `.factory/jobs/<id>/docs/`. They are never committed to
   the branch or pushed, the `factory-proof/<id>` ref included. The PR
   body's `Docs:` line lists their repo-relative paths as code spans, not
   links.
9. The draft PR opens at the first build push that puts the branch ahead of
   its base. A build that leaves no commit ahead fails with a clear reason.
10. The proof ref is pushed with `--no-verify`.
11. A failed command's reason holds a summary line plus the last 20 output
    lines. One-line places show only the summary line.
12. `mise.toml` in the module folder pins Go, golangci-lint, lefthook and
    Tailwind. `mise run install` builds `factory` into
    `${FACTORY_BIN_DIR:-$HOME/.local/bin}`. The binary is static, so it runs
    on macOS and NixOS.
13. A repo-root `lefthook.yml` formats and lints staged Go files in the
    module on pre-commit, and runs the Go tests on pre-push. Nothing else is
    checked.
14. Go tests port every case of the reference `e2e.test.ts`,
    `machine.test.ts` and `spawn.test.ts`, with fake `claude`, `pi` and `gh`
    and real git, and pass with `-race`. Tests never touch the real repo,
    even when run from a git hook.
15. `go vet`, `golangci-lint fmt --diff` and `golangci-lint run` report
    nothing.
16. `mise run demo` serves a seeded demo dashboard with fake deps.
17. One real job runs end to end with the Go binary: a scratch repo with a
    local bare origin, real `claude` agents, and a fake `gh`. Nothing is
    written to GitHub.
18. Roles, the two `factory` skills, `AGENTS.md` and `README.md` change only
    where the new CLI, config, state or toolchain needs it, and the roles
    take PR #5's changes (requirement 22).
19. The PR description has a "Before merging" note for the summarizer to
    carry. It tells Marco to:
    - delete any `docs/` file still on the branch
      (`git ls-tree -r --name-only HEAD -- docs/` lists them): T23 drops
      this job's docs, but the TS factory driving this job commits the test
      plan again after the build, and the spec, requirements and design
      again after any later planning run (`feedback-2.md`);
    - follow the package README's switch-over steps on each host;
    - run the manual pi browser check from design §6.
20. The PR adds no `docs/` folder to main. T23 drops this job's own
    `docs/*/rewrite-factory-golang.md` from the branch and keeps their
    worktree copies, which the TS factory driving this job still reads
    (`feedback-2.md`, item 1).
21. `internal/git` is tested against a temp repo with real git.
    `DeleteBranch` treats only a missing remote ref as a branch already
    gone. `Rebase` calls only a stop with unmerged paths a conflict, and
    returns any other failure as an error. `factoryOnly` says why proof refs
    skip the marker check (`feedback-2.md`, items 2 to 5).
22. The branch carries PR #5 (`enh/factory-role-permissions` at `8f48079`),
    ported to the Go factory (`feedback-3.md`):
    - every role has `tools: [read, grep, glob, bash, edit, write]`;
    - each agent run gets its own scratch folder: the run script creates
      it, exports it as `TMPDIR` and its `playwright` subfolder as
      `PLAYWRIGHT_MCP_OUTPUT_DIR`, and deletes it after the run, keeping the
      agent's exit code;
    - `roles/_common.md` has PR #5's rules: scratch work goes in `$TMPDIR`
      and the agent doesn't clean it up, `rm -rf` is blocked, files change
      with the edit tool and not with python, perl or sed scripts, and an
      agent stops any server or background process it started with
      `kill <pid>`;
    - the Playwright MCP server runs with
      `--allow-unrestricted-file-access`.

## Acceptance criteria

1. The branch contains `f7fb2cf`. Check:
   `git merge-base --is-ancestor f7fb2cf HEAD && echo contains` prints
   `contains`.
   Proof: output of that command and of `git log --oneline -3 HEAD`
2. The module is Go 1.27.4, its only direct requirements are cobra and
   goldmark, `go.mod` is tidy, and it builds. Check: in the module folder:
   - `go list -m -f '{{.GoVersion}}'` prints `1.27.4`;
   - `go list -m -f '{{if not .Indirect}}{{.Path}}{{end}}' all | grep .`
     prints the module path, `github.com/spf13/cobra` and
     `github.com/yuin/goldmark`, and nothing else;
   - `go mod tidy -diff` exits 0 and prints nothing;
   - `go build ./...` exits 0.
   Proof: output of `go list -m -f '{{.GoVersion}}' && go list -m -f '{{if not .Indirect}}{{.Path}}{{end}}' all | grep . && go mod tidy -diff && go build ./... && echo built`
3. `.factory.json` is deep-merged over the defaults, then strictly decoded.
   Check: `go test -race -v -run TestLoad ./internal/config/` passes cases
   where:
   - no file gives `Defaults()`;
   - `{"models":{"claude":{"low":"x"}}}` keeps `medium: sonnet` and
     `high: opus`;
   - a partial `timeoutsMin` and a single `hooks` key keep the rest;
   - `validators` replaces the array, and `"base": null` gives `""`;
   - `docs`, `docsCommitType` and `roles.<name>.harness` fail as unknown
     fields, with the file path in the message;
   - an unknown validator, a bad `defaultHarness` and a non-object file
     fail with the reference messages.
   Proof: output of `go test -race -v -run TestLoad ./internal/config/`
4. The state machine is ported case for case. Check:
   `go test -race -v ./internal/machine/` passes, and each `test` and
   `test.each` in the reference `src/__tests__/machine.test.ts` (53 calls at
   `f7fb2cf`) has a Go test or table row named after it. Both "never mutates
   its input" cases compare against a `Clone()` taken before the call.
   Proof: output of `go test -race -v ./internal/machine/`
5. Browser roles get Playwright on both harnesses, and other roles get
   neither. Check: `go test -race -v -run TestCommand ./internal/harness/`
   passes cases where:
   - a claude browser role's command has
     `--mcp-config <jobDir>/run/playwright.mcp.json` and the 12
     `mcp__playwright__browser_*` tools;
   - a pi browser role's command has `-e <jobDir>/run/playwright.pi.js`,
     and its `--tools` names those 12 tools;
   - both files are written with mode `0600`, outside the worktree, and
     name `@playwright/mcp@0.0.86` with `--isolated`, `--headless` and
     `--allow-unrestricted-file-access`;
   - a non-browser role on either harness gets no MCP flag and no file.
   Proof: output of `go test -race -v -run TestCommand ./internal/harness/`
6. Agent processes are detached, killable as a tree, and reaped, and
   notifications use the OS tool. Check: `go test -race -v ./internal/proc/`
   passes:
   - the two cases of the reference `spawn.test.ts`: a background agent is
     alive, then `Kill` takes its whole tree; a quick agent leaves its exit
     code, and `IsAlive` is false afterwards;
   - an `ExitError` test: 25 output lines keep the last 20 non-empty ones
     under the summary line `<cmd> failed (exit N): <last line>`;
   - a `Notify` test with a fake runner: `osascript` on darwin,
     `notify-send` on linux, and no error when the tool fails.
   Proof: output of `go test -race -v ./internal/proc/`
7. Tests that run git never touch the real repo, even with git's
   repo-location variables set. Check:
   `go test -race -v -run 'TestTempRepo|TestGitEnvCleared' ./internal/testkit/`
   passes. `TestGitEnvCleared` reruns `TestTempRepo` with `GIT_DIR`,
   `GIT_WORK_TREE` and `GIT_INDEX_FILE` pointing at a sentinel repo, and the
   sentinel's `HEAD`, refs and `.git/config` are unchanged.
   Proof: output of that command
8. The end-to-end suite ports every reference case, with real git, the
   embedded roles, fake agents and fake `gh`. Check:
   `go test -race -v ./internal/e2e/` passes a test named after each of the
   12 tests in the reference `src/__tests__/e2e.test.ts`. They run from
   happy path through "an answer with no pending question, or outside the
   grill, is refused". The tests below (criteria 9 to 13) pass too.
   Proof: output of `go test -race -v ./internal/e2e/`
9. The harness is chosen per job. Check:
   `go test -race -v -run Harness ./internal/e2e/` passes cases where:
   - `factory new --harness pi` writes `"harness": "pi"` to `job.json`,
     and every agent the job starts gets harness `pi` in `CommandFor`,
     browser roles included;
   - no flag gives `"harness": "claude"`;
   - `--harness foo` fails before any job folder, branch or worktree
     exists.
   Proof: output of that command
10. Job docs never leave the job folder. Check: the e2e happy path asserts
    that:
    - the five docs exist as `<jobDir>/docs/{requirements,tech-discovery,design,spec,test-plan}.md`;
    - origin's job branch has no `docs/` file and no `docs: … for <id>`
      commit;
    - `factory-proof/<id>` on origin holds only proof files;
    - the PR body's `Docs:` line holds repo-relative code-span paths and no
      `](` link;
    - each task prompt's `Docs:` line holds absolute `<jobDir>/docs/` paths.
    Proof: output of `go test -race -v -run 'TestE2E/happy' ./internal/e2e/`
    (or the happy-path test's actual name)
11. The proof ref is pushed with `--no-verify`. Check: the e2e temp repo has
    a `pre-push` hook that rejects `refs/heads/factory-proof/*`, and the
    happy path still ends `done` with `factory-proof/<id>` on origin.
    Proof: the same test output as criterion 10, plus
    `grep -n 'no-verify' internal/driver/*.go`
12. The draft PR opens at the first build push. Check: the e2e happy path
    asserts that the job's `activity.log` shows `opened draft PR` after the
    first builder's line and not during preflight, and that fakegh's
    `calls.jsonl` has exactly one `pr create`. A test where every builder leaves
    no commit ends with the reason
    `build made no commits ahead of <base>: nothing to open a PR for` and no
    `pr create`.
    Proof: output of `go test -race -v -run 'TestE2E/(happy|NoCommits)' ./internal/e2e/`
    (or the tests' actual names)
13. A failure's reason shows the last lines of output, and one-line places
    show only its first line. Check: an e2e test runs a `prOpened` hook that
    prints 25 lines and exits 1, and asserts that:
    - `job.json`'s `reason` holds the summary line plus the last 20 lines;
    - `factory status <id>` prints all of them;
    - the `factory status` table row, the activity line and the PR headline
      hold only the summary line.
    `go test -race -v -run Headline ./internal/ui/` passes too.
    Proof: output of both test commands
14. The dashboard serves on `localhost` behind its guards. Check:
    `go test -race -v ./internal/dashboard/` passes cases where:
    - a Host other than `localhost:<port>` or `127.0.0.1:<port>` gets 403;
    - a POST with a foreign Origin, or without `X-Factory: 1`, gets 403;
    - doc and file paths outside the job folder, a symlink escape included,
      get 403, and a missing file gets 404;
    - a rendered doc shows raw HTML, inline and block, as escaped text:
      `<script>alert(1)</script>` and `<img src=x onerror=alert(1)>` come
      out as `&lt;script&gt;alert(1)&lt;/script&gt;` and
      `&lt;img src=x onerror=alert(1)&gt;`, with no `<script` or
      `<img src=x` tag and no `raw HTML omitted` comment
      (`TestMarkdownIsSafe`);
    - in the same test, a link or autolink whose destination isn't http(s)
      with a host, `mailto:` with an address, relative or `#`
      (`javascript:`, `//host`, a bare `mailto:`) renders as its label
      text, with no `<a>` around it and no `href=""`. The destination is
      judged as goldmark writes it, after its backslash escapes and entity
      references resolve: `[enc](/&#x2F;evil.example/x)`,
      `[dec](/&#47;evil.example/x)`, `[named](/&sol;evil.example/x)` and a
      reference link to the definition `[r]: /&#x2F;evil.example/x` render
      as their labels too, and so does `[nomail](mailto:)`;
    - in the same test, an email address is a `mailto:` link over its
      text: the bare `a@b.co`, the autolink `<c@d.co>` and
      `[mail](mailto:e@f.co)` render as
      `<a href="mailto:a@b.co" target="_blank" rel="noopener noreferrer">a@b.co</a>`,
      `<a href="mailto:c@d.co" target="_blank" rel="noopener noreferrer">c@d.co</a>`
      and
      `<a href="mailto:e@f.co" target="_blank" rel="noopener noreferrer">mail</a>`;
    - in the same test, every link that stays opens in a new tab with
      `target="_blank" rel="noopener noreferrer"`: a `[text](https://…)`
      link, a bare `https://` URL that GFM links, an `<https://…>` autolink
      and a relative file link. Relative links and images still point at
      the job's file endpoint;
    - approve and retry get 409 while a live driver holds the lock;
    - every response carries
      `Content-Security-Policy: default-src 'self'; img-src 'self' data:` and
      `Cache-Control: no-store`;
    - the page's `htmx-config` meta has `"includeIndicatorStyles":false`
      and `"allowEval":false`.
    Then `factory dashboard --port 0` prints `http://localhost:<port>`, and
    `curl -sI` on it shows the CSP header.
    Proof: output of the test command and of the `curl -sI`
15. The demo dashboard shows the board and the "Needs you" list. Check:
    `mise run demo`, then open `http://localhost:8000`. The page shows:
    - the header: project name, counts of running, needs-you and done jobs,
      a green sync dot, "Notify me" while the permission is undecided, and
      `?`. From the first load, before any poll, the tab title reads
      `(<n>) Software Factory – <project>` when n jobs need you, and
      `Software Factory – <project>` when none do;
    - "Needs you", with one ticket per waiting job (grill, review, env,
      escalation and failure in the demo), each with its kind's actions
      (design UI section). The failure ticket shows the reason's headline,
      with a "details" toggle that shows the tail;
    - "Read why" on an env or escalation ticket opens the drawer at the
      reason file, and "Open logs" on a failure ticket opens the drawer on
      Logs. After either, a tab click and then a card click still work, and
      the console shows no `htmx:targetError`;
    - when the drawer opens or a tab is clicked, the side list scrolls so
      the picked item is in view: at 390 px wide, "Read why" on the
      escalation ticket opens Trips with `trip-1/build-judge.md` picked and
      inside the strip's visible box, with no scrolling by hand;
    - the columns Discovery, Building, Validation, Deploy and Done, with
      cards showing id, feature, step `(k/n)` and age;
    - running cards and tickets show the current trip's verdict chips, as
      the reference's `chips()` does: before validation, a `review` row with
      one chip per lens in `handoff.Lenses` order, then a `judge` chip for
      the build judge; once validation has started, a `validation` row with
      the validators in `config.KnownValidators` order, then the validation
      judge. A judge whose stage is running shows `pending`. Done and
      discarded cards show no chips. Chips are daisyUI badges, the same
      shape and size as the card's other badges: soft in the verdict's
      tone, a dashed border (`badge-dash`) while pending, bold for the
      judge;
    - discarded jobs after "Show discarded" is turned on.
    `go test -race -v -run 'TestBoardChips|TestPageTitleCount' ./internal/dashboard/`
    passes too, and `grep -n '\.chip' internal/dashboard/web/app.css`
    prints nothing.
    Proof: screenshot of the demo page with chips on a review card and a
    validation card, next to the card's other badges; screenshot with
    "Show discarded" on and a failure ticket's details open; screenshots of
    the drawer after "Read why" and after "Open logs", each followed by a
    tab click; at 390 px, a screenshot of the drawer right after "Read why"
    on the escalation ticket, with the picked judge file visible in the
    Trips strip, plus the strip's `scrollLeft` and the bounding boxes of
    the strip and the pick as the browser tool reports them;
    `document.title` as the browser tool reports it right after the page
    loads; output of the test command and of the `grep`
16. The job drawer has Timeline, Docs, Trips and Logs. Check: in the demo,
    click a card (or select it and press Enter):
    - Timeline lists activity lines;
    - Docs lists the five docs as present or "not yet", and a click renders
      one from `<jobDir>/docs/` as Markdown. Rendered Markdown reads in size
      order: body 14px, `h1` 20px, `h2` 16px, `h3` 14.5px (computed styles);
    - Trips lists trip files, and a click renders one;
    - Logs shows a picker, newest first, and the view follows the end;
    - ←/→ on the tab bar move to the next or previous tab, wrapping, and
      after any tab switch, by click or key, focus is on the active tab;
    - Esc closes the drawer and returns focus to the card or ticket that
      opened it, even after a board poll has replaced that element;
    - while the drawer is open, on every tab, one poll refreshes its header
      and the active tab's list: a doc written into the open job's `docs/`
      turns from "not yet" to present on Docs, and a new agent log shows in
      the Logs picker, while the picked item and the open view stay;
    - a poll that finds nothing changed answers `204 No Content` and leaves
      the page alone: while no job moves, the network list shows the
      `/board?sig=…` and `/jobs/…&sig=…` polls answered 204. The drawer's
      `sig` covers only what its header and list show, so the clock alone
      never changes it: in the minute after the open job's `job.json` is
      written (its card's age counts seconds), the drawer's polls still
      answer 204, while the board's may answer 200 as the ages tick;
    - a poll that does change something leaves focus where it was, on a
      side-list pick, the header's Approve or a ticket's Read why, and the
      side list keeps its scroll: at 390 px wide, the Trips strip scrolled
      sideways stays scrolled;
    - Approve or Feedback sent from the drawer updates its header at once;
    - after the drawer closes, the page makes no more `/jobs/` requests;
    - the browser console shows no CSP error while tabs load.
    `go test -race -v -run 'TestPollSig|TestControlIDs' ./internal/dashboard/`
    passes too. `TestPollSig` includes a drawer poll after only the clock
    moved, on a job written seconds before, which gets 204.
    Proof: one screenshot per tab; screenshots of Docs before and after a
    doc is written into the open job's `docs/`, of the drawer header before
    and after Approve inside it, of the focused tab after ←/→, of the
    focused card after Esc following a poll, of focus on a pick and on the
    header's Approve after a poll that changed the drawer, and at 390 px of
    the Trips strip scrolled sideways before and after such a poll; the
    browser's network request list showing 204 board and drawer polls while
    no job moves, 204 drawer polls within a minute of a write to the open
    job's `job.json`, and no `/jobs/` request after the drawer closes;
    output of the test command
17. Actions, toasts, shortcuts and live refresh work. Check: in the demo:
    - Approve on a review ticket removes it from "Needs you" without a page
      reload;
    - Feedback text survives a poll and sends on ⌘/Ctrl+Enter;
    - Discard asks before it acts, and says what is true:
      `Discard <id>? This closes PR #<n> and deletes <branch> and its worktree. The job folder stays.`
      for a job with a PR, and
      `Discard <id>? This deletes <branch> and its worktree. The job folder stays.`
      for one without;
    - an action the server refuses (for example approving a job that isn't
      waiting) shows a toast with the server's message;
    - a stage change between polls shows a `<id>: <from> → <to>` toast, and
      nothing else does: with a drawer open for 10 s on a waiting job, no
      stage change and notifications allowed, no toast and no browser
      notification appear;
    - `j`/`k` move the selection, `a` approves, `f` focuses feedback, `?`
      opens help, Esc closes it, and keys are ignored while typing;
    - the help's "Send the feedback" row shows `⌘` on macOS and `Ctrl`
      elsewhere, like the feedback boxes.
    `go test -race -v -run TestDiscardConfirm ./internal/dashboard/` passes
    too, and `grep -n 'data-job' internal/dashboard/templates/drawer.html`
    prints nothing.
    Proof: screenshots of the board before and after Approve, the error
    toast, the stage-change toast, the drawer open for 10 s on a waiting
    job with no toast, and the help dialog on macOS and with
    `navigator.platform` set to a Linux value; the count of browser
    notifications in those 10 s (0); the Discard confirm text for a job
    with and without a PR (screenshot, or the dialog message as the browser
    tool reports it); output of the test command and of the `grep`
18. No TypeScript or Bun file is left in the factory package. Check:
    `git ls-files stow/factory | grep -E '\.ts$|(^|/)(package\.json|bun\.lock|tsconfig\.json)$|^stow/factory/\.local/bin/'`
    prints nothing.
    Proof: output of that command and of `git ls-files stow/factory | head -50`
19. The binary has every command and no `attach`. Check:
    `"$d/factory" --help` lists `answer`, `approve`, `dashboard`,
    `discard`, `feedback`, `logs`, `new`, `run`, `status` and `unblock`.
    `"$d/factory" new --help` shows `--harness`. `"$d/factory" attach` fails
    as an unknown command. Here `$d` is the folder of criterion 20.
    Proof: output of the three commands
20. `mise run install` builds a static binary into `FACTORY_BIN_DIR`, with
    `~/.local/bin` as the default. Check: in the module folder:
    - `mise.toml` pins exact versions of `go` (1.27.4), `golangci-lint`,
      `lefthook` and `github:tailwindlabs/tailwindcss`;
    - `d=$(mktemp -d) && FACTORY_BIN_DIR="$d" mise run install && "$d/factory" --help`
      succeeds;
    - `mise tasks info install` shows `${FACTORY_BIN_DIR:-$HOME/.local/bin}`;
    - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$d/factory-linux" ./cmd/factory && file "$d/factory-linux"`
      reports a statically linked x86-64 ELF;
    - `ls -la ~/.local/bin/factory` is the same before and after.
    Proof: output of those commands
21. lefthook checks only the module's Go files. Check: at the repo root:
    - `lefthook validate` passes;
    - `lefthook dump` shows the `factory fmt` and `factory lint` pre-commit
      jobs and the `factory test` pre-push job, each with
      `root: stow/factory/.local/share/factory/` and `glob: "*.go"`;
    - `lefthook run pre-commit --all-files --no-auto-install --no-stage-fixed`
      runs both pre-commit jobs, and they pass;
    - `lefthook run pre-push --all-files --no-auto-install` runs
      `factory test`, and it passes;
    - `lefthook run pre-commit --file README.md --no-auto-install` skips
      every job;
    - `ls "$(git rev-parse --git-common-dir)/hooks"` shows no new lefthook
      hook.
    Proof: output of those commands
22. Tidy, format, vet, lint and tests are clean. Check: `mise run check` in
    the module folder exits 0. It runs `go mod tidy -diff` (prints
    nothing), `golangci-lint fmt --diff` (prints nothing), `go vet ./...`
    (silent), `golangci-lint run ./...` (`0 issues`) and
    `go test -race ./...` (every package passes).
    `go test -race -count=1 ./...` passes too, so no result is cached.
    Proof: output of `mise run check` and of `go test -race -count=1 ./...`
23. Docs, skills and roles change only where the Go CLI needs it. Check:
    - `git diff --stat origin/main...HEAD -- stow/factory/.local/share/factory/roles/`
      lists `_common.md` and the 20 roles PR #5 changes, and no other role;
      `git diff 8f48079 HEAD -- stow/factory/.local/share/factory/roles/`
      shows one hunk, `_common.md`'s `Docs` line, which says the docs are
      in the job folder. Every other role change is PR #5's (criterion 38);
    - `grep -n bun AGENTS.md README.md stow/claude/.claude/skills/factory/SKILL.md stow/pi/.pi/agent/skills/factory/SKILL.md`
      shows only `task-pipeline` lines;
    - `AGENTS.md` names `mise run check`, `mise run demo`, `localhost`,
      `lefthook.yml`, `--no-auto-install`, a `## Blueprint` pointer to the
      package README, and `lefthook install` plus `mise run install`
      without `FACTORY_BIN_DIR` in the commands agents never run;
    - both skills say to run `mise run install` in the module folder, and
      mention `--harness pi`;
    - the package `README.md` covers the commands with `--harness`, the
      config keys and merge rule, the state with each agent run's scratch
      folder (`TMPDIR`, deleted after the run), browser roles with the
      Playwright flags (`--allow-unrestricted-file-access` included) and the
      two pi notes, install, checks, tests, the demo, the conventions and
      the switch-over steps;
    - the package README's "Dependency injection" convention names
      `deps.Deps` in `internal/deps`, and `grep -n 'app\.Deps' README.md`
      in the module folder prints nothing;
    - the package README's checks line names `go mod tidy -diff`, and
      `AGENTS.md`'s `stow/factory/` validation row lists tidy among what
      `mise run check` runs.
    Proof: output of the two `git diff` commands and the `grep` commands,
    plus
    `grep -n -E 'mise run (check|demo|install)|Blueprint|no-auto-install|localhost|tidy' AGENTS.md`
    and, in the module folder,
    `grep -n -E 'deps\.Deps|app\.Deps|tidy|TMPDIR|allow-unrestricted' README.md`
24. A real job runs end to end with the Go binary and writes nothing to
    GitHub. Check: in a scratch repo with a local bare `origin`, `fakegh`
    first on `PATH` as `gh`, and real `claude`, a tiny request goes from
    `factory new` to `done`:
    - `factory status <id>` shows `done`;
    - fakegh's `calls.jsonl` has `pr create --draft` and `pr ready`;
    - the bare origin has the job branch and `factory-proof/<id>`, and the
      branch has no `docs/` file;
    - `.factory/jobs/<id>/docs/` holds the five docs.
    Proof: output of those four checks, and the job's `activity.log`
25. `factory answer` shows the real cause when a job can't be loaded.
    Check: `go test -race -v -run TestGrillTurnErrors ./internal/driver/`
    passes cases where:
    - no `job.json` gives a `*machine.CommandError` reading
      `no job <id> (see: factory status)`;
    - a `.factory.json` with an unknown key gives the config error, with no
      `no job` in it; the test asserts that the message holds both the
      file's path and the key;
    - a `job.json` with `"version": 2` gives the job load error, with no
      `no job` in it.
    Proof: output of that command
26. A job that stops on a failure writes the full reason to `driver.log`.
    Check: `go test -race -v -run TestStopLogsFullReason ./internal/driver/`
    passes: with a multi-line failure reason, what the driver logs through
    `deps.Log` (a background driver's `logs/driver.log`) holds the summary
    line and every tail line, while the activity line holds only the
    summary line.
    Proof: output of that command
27. Color has one rule, shared by the agent-output formatter, the CLI's
    output and its `factory: <msg>` error line. Check, in the module folder:
    - `go test -race -v -run TestUseColor ./internal/tail/` passes a table
      of the rule over the environment and whether the writer is a
      terminal: a terminal with no variable gives color; a terminal with
      `NO_COLOR` set to `1` or to an empty string gives none; a
      non-terminal with `FORCE_COLOR=1` gives color, even with
      `NO_COLOR=1`; `FORCE_COLOR=0` forces nothing (color on a terminal,
      none elsewhere). Each row sets the variables itself, read through the
      same lookup `UseColor` uses, so the empty-`NO_COLOR` row fails if the
      rule reads `NO_COLOR` as `os.Getenv("NO_COLOR") != ""`;
    - `grep -rn -E 'func (paint|useColor|isTerminal)\b' internal/cli`
      prints nothing;
    - `grep -rn ModeCharDevice internal --include='*.go'` prints one line,
      in `internal/tail`.
    Proof: output of the test command, of the two `grep` commands and of
    `grep -n NO_COLOR internal/tail/tail_test.go`
28. Each domain list is defined once, and dead code is gone. Check, in the
    module folder:
    - `grep -rn -E '\b(docKinds|lenses|validators|harnesses) *=' internal --include='*.go' | grep -v _test.go`
      prints nothing;
    - `grep -rn -E '!= config\.(Claude|Pi)' internal --include='*.go'`
      prints nothing;
    - `go doc ./internal/job DocKinds`, `go doc ./internal/config Harnesses`
      and `go doc ./internal/config Harness.Valid` each print a
      declaration;
    - `grep -rn CommitPaths internal` prints nothing.
    Proof: output of those commands
29. In the drawer, a doc's raw HTML shows as text, an unsafe link is plain
    text, and a link opens in a new tab. Check: in the demo
    (`mise run demo`), open `dark-mode`'s drawer, then Docs, then tech
    discovery:
    - the second Findings bullet reads
      `A review once shipped this in a comment: <img src=x onerror=alert(1)> (it must show as text).`,
      tag included;
    - the fenced `<script>` block shows as code;
    - in Risks, "Old prototype" is plain text with no link style, and a
      click on it neither reloads the page nor closes the drawer, while
      "the issue" is a link: a click opens it in a new browser tab, and the
      dashboard's tab keeps its drawer open on the doc;
    - no alert opens, and the console shows no CSP error.
    Then open `search-filters`' drawer, then Trips, then
    `validation-e2e.env1.md`: the bare URL `https://qa-47.shop.acme.dev` is
    a link, and a click opens it in a new tab while the dashboard's tab
    keeps its drawer open on that file.
    Proof: screenshot of that doc in the drawer; the Risks bullet's
    `outerHTML` and the bare URL's `<a>` `outerHTML` as the browser tool
    reports them; the browser tool's tab list after each of the two clicks;
    a screenshot of the dashboard's tab after each click, drawer still open
30. The drawer remembers each tab's pick while it stays on one job, and
    opens on the last tab used, as the reference's `drawer.pick` and
    `drawer.tab` do (`dashboard.html:1294-1320`). Check: in the demo:
    - open `rate-limit`'s drawer, click Docs and pick `design`, click
      Timeline, then Docs: `design` is still picked and shown. Then on
      Trips, pick a file other than the default, press → and ← on the tab
      bar to leave and come back: the same file is picked and shown;
    - press Esc and open `order-history`'s card: it opens on Trips, the
      last tab used, with that job's own default pick, not `rate-limit`'s;
    - "Read why" opens its tab at the reason file, and "Open logs" opens
      Logs, whatever tab was used last;
    - closing the drawer forgets the picks: reopening `rate-limit` shows
      each tab's default pick.
    In the module folder,
    `grep -n 'tab=timeline' internal/dashboard/templates/job.html internal/dashboard/static/app.js`
    prints nothing.
    Proof: screenshots of Docs with `design` picked before and after the
    round trip through Timeline, of Trips after the ←/→ round trip, and of
    `order-history`'s drawer opened on Trips with its default pick; the URL
    of the tab request that brought Docs back, with its `pick=` parameter,
    from the browser tool's request list; output of the `grep`
31. An action that gets no answer from the dashboard says so. Check: in the
    demo, with the page open, stop the demo server, then:
    - click Approve on the `search-filters` ticket: an error toast
      titled `Not done` reads `approve <id>: can't reach the dashboard`,
      and the button is enabled again;
    - type a note in a Feedback box and send it: the toast reads
      `feedback <id>: can't reach the dashboard`, and the note stays in the
      box.
    Proof: screenshot of the board with the Approve toast and the red
    "Reconnecting…" dot; screenshot of the Feedback toast with the note
    still in its box
32. An email address in a rendered doc is a `mailto:` link over its text.
    Check: in the demo (`mise run demo`), open `dark-mode`'s drawer, then
    Docs, then tech discovery:
    - the second Risks bullet reads
      `Token names need sign-off from design@acme.dev or brand@acme.dev.`,
      and both addresses are links, styled like "the issue";
    - each address's `<a>` reads
      `href="mailto:<address>" target="_blank" rel="noopener noreferrer"`
      and holds the address as its text;
    - "Old prototype" in the first Risks bullet is still plain text;
    - a click on `design@acme.dev` leaves the dashboard's tab where it was,
      with its drawer open on the doc and no toast;
    - the console shows no CSP error.
    Proof: screenshot of that doc in the drawer with both addresses as
    links; the second Risks bullet's `outerHTML` as the browser tool
    reports it; screenshot of the dashboard's tab after the click, drawer
    still open
33. `DeleteBranch` fails when origin's delete fails, and treats only a
    missing remote ref as gone. Check: in the module folder,
    `go test -race -v -run TestDeleteBranch ./internal/git/` passes cases
    on `testkit.TempRepo`, each with a branch made by `CreateWorktree`
    unless it says otherwise:
    - a branch pushed to origin is gone locally and on origin, and the call
      returns nil;
    - a branch never pushed is gone locally, and the call returns nil (git
      answers `remote ref does not exist`);
    - when `git push origin --delete` exits 128 with
      `remote: Repository not found.` on stderr (a runner that wraps
      `proc.RealRunner` and answers only that command), the call returns a
      `*proc.ExitError` whose text holds `Repository not found`;
    - a branch made with plain `git branch` and pushed is refused with an
      error holding `the factory did not create it`, and still exists
      locally and on origin;
    - `factory-proof/<id>`, pushed to origin from an orphan commit and
      absent locally, is gone from origin, and the call returns nil.
    `grep -n 'remoteGone *=' internal/git/git.go` prints a pattern that
    holds `remote ref does not exist` and not `not found`.
    Proof: output of the test command and of the `grep`
34. `Rebase` reports a conflict only for a real conflict. Check: in the
    module folder, `go test -race -v -run TestRebase ./internal/git/` passes
    cases on a worktree from `CreateWorktree`, with `rebase.autoStash` set
    to `false` in the temp repo:
    - origin's base gains a commit that touches another file: conflict
      false, a nil error, and `origin/<base>` is an ancestor of HEAD;
    - origin's base and the branch change the same line of one file:
      conflict true, a nil error, HEAD is the branch's commit from before,
      and no rebase is in progress (neither `rebase-merge` nor
      `rebase-apply` exists at its `git rev-parse --git-path`);
    - origin's base gains a commit, and a tracked file in the worktree has
      an unstaged change: conflict false, a `*proc.ExitError`, the change is
      still in the file, and HEAD is unchanged;
    - a base that origin doesn't have: conflict false and an error.
    `grep -n CONFLICT internal/git/git.go` prints nothing.
    Proof: output of the test command and of the `grep`
35. `CreateWorktree` marks its branch, and `Push` keeps to the factory's
    branches and force-pushes with a lease. Check: in the module folder,
    `go test -race -v -run 'TestCreateWorktree|TestPush' ./internal/git/`
    passes cases where:
    - `CreateWorktree` makes the worktree on a new branch at
      `origin/<base>` and sets `branch.<name>.factory` to `true`;
    - a marked branch with a new commit reaches origin;
    - after that commit is amended, `Push` without force returns a
      `*proc.ExitError` and origin keeps the old commit; with force, origin
      has the amended one;
    - a branch made with plain `git branch` is refused with an error
      holding `the factory did not create it`, and origin has no such
      branch.
    Proof: output of the test command
36. `factoryOnly` says why proof refs skip the marker check. Check:
    `internal/git/git.go` has a comment by the `factory-proof/` check that
    says the driver pushes proof refs straight to origin from an orphan
    commit (`pushProof` in `internal/driver/pr.go`), so `CreateWorktree`
    never marks them; that they carry only proof files; and that only
    `Discard` deletes one, for its own job id. The check itself is
    unchanged.
    Proof: output of `grep -n -B8 -A2 'factory-proof/' internal/git/git.go`
    in the module folder
37. No doc of this job is on the branch but the test plan the TS factory
    commits after the build, and the worktree still has all five. Check, at
    the worktree root:
    - `git ls-tree -r --name-only HEAD -- docs/ | grep -v '^docs/test-plans/rewrite-factory-golang.md$'`
      prints nothing;
    - `ls docs/*/rewrite-factory-golang.md` lists the five docs.
    Proof: output of `git ls-tree -r --name-only HEAD -- docs/`,
    `git diff --stat origin/main...HEAD -- docs/` and
    `ls docs/*/rewrite-factory-golang.md`, taken right after the last
    commit that drops the docs (T23, then T25), when the first two print
    nothing
38. Every role has the edit tool, and `_common.md` has PR #5's rules for
    scratch work, edits and servers (`feedback-3.md` items 1 and 3). Check,
    in the module folder:
    - `grep -L '^tools: \[read, grep, glob, bash, edit, write\]$' roles/[a-z]*.md`
      prints nothing, and `grep -l '^tools:' roles/[a-z]*.md | wc -l`
      prints 27;
    - the `## Never` list in `roles/_common.md` says, in PR #5's words: put
      scratch work in `$TMPDIR`; each run gets its own, and the factory
      deletes it afterwards, so don't clean it up; `rm -rf` is blocked;
      change files with the edit tool, not with python, perl or sed
      scripts; stop any server or background process you started, with
      `kill <pid>`. "use the system temp folder for scratch work" is gone;
    - `git diff 8f48079 HEAD -- roles/` shows only the `Docs` line hunk of
      `_common.md`.
    Proof: output of the two `grep` commands,
    `grep -n -A5 '^- Never write a file other' roles/_common.md` and
    `git diff 8f48079 HEAD -- roles/`
39. Each agent run gets its own scratch folder, deleted after the run, and
    the agent's exit code still reaches the done file (item 2 of
    `feedback-3.md`). Check: in the module folder,
    `go test -race -count=1 -v -run 'TestWriteRunScript|TestRunScriptScratch' ./internal/proc/`
    passes:
    - `TestWriteRunScript`: the script's lines are the shebang,
      `set -o pipefail`, the `cd … || { echo 97 > …; exit 97; }` line,
      `mkdir -p <tmp> && export TMPDIR=<tmp> PLAYWRIGHT_MCP_OUTPUT_DIR=<tmp>/playwright`
      with `<tmp>` the single-quoted `<script>.tmp`, the command with its
      `tee` and `tail` pipes, `status="${PIPESTATUS[0]}"`, `rm -rf <tmp>`
      and `echo "$status" > <done>`;
    - `TestRunScriptScratch`: `InlineSpawner` with `proc.RealRunner` runs a
      command that writes `$TMPDIR` and `$PLAYWRIGHT_MCP_OUTPUT_DIR` to a
      file outside the scratch folder, creates a file in `$TMPDIR`, and
      exits 3. Afterwards the done file holds `3`, the two values are
      `<script>.tmp` and `<script>.tmp/playwright`, and `<script>.tmp` is
      gone.
    Proof: output of that `go test` command

## Out of scope

- chrome-relay; `task-pipeline` and the pi skills and workflows built on it.
- Migrating, detecting or explaining old `job.json` v2 files or old
  `.factory.json` keys. Unknown keys simply fail decoding.
- New dashboard features, the `/api/*` JSON endpoints (dropped), dashboard
  auth.
- A Nix package, any `.nix` change, hooks for non-Go files.
- Editing this job's own `docs/*/rewrite-factory-golang.md`, or deleting
  their worktree copies: the TS factory driving this job and every later
  role read them there. Only T23 touches them, and only to drop them from
  the index.
- Changing the TS factory on `origin/main` so it stops committing docs:
  builders never touch main, and the Go factory already keeps docs in the
  job folder (requirement 8).
- Tightening `branchNotFound`, or narrowing `factoryOnly`'s proof
  exemption.
- The untracked `feedback.md` in the main checkout.
- Running `lefthook install`, `mise run install` without a temp
  `FACTORY_BIN_DIR`, `./stow.sh` or any `make` target that changes the
  system.
- A live pi agent run: the job's access has no pi (requirements, Access).
- Role changes beyond `roles/_common.md`'s `Docs` line.
- Test libraries (testify and the like) and Go dependencies other than
  cobra and goldmark.
- The notes the build judge dismissed (its `## Dismissed`): the double
  write on an unknown id, auth, AppleScript escaping, per-action success
  toasts, a × on toasts, a light theme, a focus trap, and the like. The
  Trips strip at 390 px is no longer among them: the trip-3 judge brought
  it back as parity (criterion 15, T17).
- `golang.org/x/text` for `Slugify`, or any other new dependency.
- A poll per drawer tab, or a JSON endpoint, for the drawer refresh.
- A ←/→ row in the help dialog: the reference's help has none.
- idiomorph or any other new vendored library, and focus or scroll code
  per control in `app.js`. The poll fix is the `sig` rule, ids and child
  swaps (T15). The one scroll step `app.js` gets is the reference's
  `revealPick`, on a full drawer swap (T17).
- A `sig` on the log view's own follow poll.
- The notes the trip-2 build judge dismissed (its `## Dismissed`): the
  repeated summary line in `driver.log`, the two ANSI wrappers, focus after
  the feedback box goes away, a toast over the drawer's ✕, and the trip-1
  carry-overs.
- The notes the trip-3 build judge dismissed (its `## Dismissed`): pending
  chips at full brightness, the Timeline `#drawer-list` wrapper, `logsTab`
  rebuilding its paths, the two ways `/board` and `/jobs/{id}` tell a poll,
  and the `tab-<name>` ids.
- Changing what the board's `sig` covers. Cards and tickets show ages, so
  it ticks with them.
- Changing how images render. Relative ones keep going through the file
  endpoint, and the CSP blocks the rest. The `safeHref` rule is for links.
- Keeping the drawer's picks or last tab across a page reload, or the picks
  across a close: the reference kept both in memory, and its close forgot
  the picks.
- Any server change for the drawer's picks: `drawer` already honours
  `pick`.
- The notes the trip-4 validation judge dismissed (its `## Dismissed`): two
  clicks through the scrim, the old tab's underline on a slow network, the
  toast over the drawer's ✕, the id twice in a toast, the csv-export seed's
  trips, the age badge wrap, C29's wording, the `FAKE_GH_DIR` step of the
  test plan, and `README.md:53`.
- The notes the trip-5 build judge dismissed (its `## Dismissed`): the
  commit message length, the trip-4 carry-overs, a `\`-prefixed relative
  destination that 404s, a GET with no answer showing only the red dot,
  focus after a failed Send, an HTML block as one paragraph, the email
  autolink's lost angle brackets, the toast over the header's dot, design
  §9's wording, and htmx's console errors during an outage.
- Changing the demo seed in trip 6: `dark-mode`'s Risks bullet and
  `search-filters`' `validation-e2e.env1.md` already hold the links
  criterion 29 needs, and the tests cover the encoded `//host` forms.
- Changing `app.js`, the templates or the server in trip 6: both link
  findings are in `markdown.go`.
- The notes the trip-6 build judge dismissed (its `## Dismissed`): the
  repeated `SetAttributeString` pair, the off-host image `src` the CSP
  blocks, `#frag` opening in a new tab, the stale Target on `:5114`, a
  relative `.md` link opening the raw file, and the untracked
  `.playwright-mcp/` folder.
- Link schemes other than http(s) and `mailto:` (`tel:`, `ftp://`): the
  human picked `mailto:` only.
- Changing `app.js`, the templates or the server for email links: the
  change is in `markdown.go`, and links already open in a new tab.
- The trip-6 build judge's question 2, a toast on a GET that gets no
  answer: `feedback-1.md` doesn't take it up, so only the four POST actions
  toast, and T19's `[behaviour]` assumption stands.
- Keeping the angle brackets of `<a@b.co>` around its link: CommonMark
  drops them, and the trip-5 judge dismissed it.
- Merging or cherry-picking `8f48079` or
  `origin/enh/factory-role-permissions`: it would bring back `src/spawn.ts`
  and `mcp/playwright.json`. Its changes are ported instead (T24, T25).
- Anything on PR #5 or its branch: the factory never touches the remote,
  and whether to close or merge PR #5 is the human's call.
- Deleting a scratch folder that a killed or timed-out agent leaves behind,
  with a `trap` or a sweep: PR #5 deletes it only after the agent exits.
- The "system temp folder" wording in `resolver.md:49`,
  `reviewer-ui.md:48` and `reviewer-ux.md:46`: PR #5 keeps it, and the
  roles stay word for word PR #5's. For those roles `$TMPDIR` is that
  folder now.
- Other Playwright flags, or a Playwright version other than `0.0.86`.

## Assumptions

- [impl] `Deps` lives in `internal/deps`, not `internal/app`: `app` imports
  `driver` (`New` → `GrillTurn`), and `driver` needs `Deps`. Go forbids the
  cycle.
- [impl] The backend port is split into six tasks by layer (T2–T7).
  Builders run at the medium tier (30-minute timeout), and the reference is
  about 4.5k lines of TS plus 1k of tests. Each task leaves the module
  building, with its tests passing.
- [impl] `factory dashboard`'s cobra command lands with the dashboard (T8),
  so no stub command ever exists.
- [impl] Tailwind in `mise.toml`, plus the `css` and `demo` tasks, land with
  the dashboard (T8). T1 writes the tools and tasks it can already run.
- [impl] Go tests are named after the reference test titles, so criteria 4,
  6 and 8 can be checked with `go test -v`.
- [impl] Every `lefthook run` carries `--no-auto-install`. Without it,
  lefthook installs hooks into the shared `.git/hooks` (`lefthook run
  --help`).
- [impl] NixOS is checked by cross-compiling for `linux/amd64`. `laptop` and
  `homelab` are `x86_64-linux` (`hosts/*/hardware-configuration.nix:43`),
  and no Linux host is reachable from this job.
- [impl] `AGENTS.md` gets a `## Blueprint` section that points at the
  package README's conventions. The planning rules require new patterns to
  be recorded in the blueprint.
- [impl] The real run is its own task (T10). It works in a fixed scratch
  folder, `${TMPDIR:-/tmp}/factory-real-run`, so a retried builder resumes
  the same job: a full job with real agents can take longer than one
  builder's 30-minute window. Its `.factory.json` follows design Risk 16:
  `validators: ["e2e"]`, `maxTrips: 1`, `models.claude.high: "sonnet"`.
- [impl] The merge commit message follows the repo's convention:
  `enh: merge main at f7fb2cf`.
- [behaviour] Requirement 6's "a browser role run on pi can drive a browser"
  is proven by the command-line test and the generated extension
  (criterion 5), not by a live pi run. The requirements' Access excludes
  pi. The manual check from design §6 goes in the PR's "Before merging"
  note (requirement 19) and the package README.
- [impl] `job.DocKinds` owns the list of job docs: `job.Paths.Doc` defines
  their files, and `driver`, `harness` and `dashboard` already import
  `job`. The drawer shows each kind with `-` read as a space.
- [impl] `config.Harnesses` and `Harness.Valid()` are the one harness
  check. The lenses stay in `handoff.Lenses` and the validators in
  `config.KnownValidators`, where they already live.
- [impl] The color rule stays the reference's (`src/tail.ts` `useColor` at
  `f7fb2cf`): a `FORCE_COLOR` other than empty or `0` turns color on;
  otherwise any `NO_COLOR`, even empty, turns it off; otherwise the writer
  must be a terminal. It lives in `tail` as a pure function of the
  environment and the terminal check, so terminal cases can be tested.
- [impl] `GrillTurn` maps only a missing `job.json` to `no job …`, as
  `src/driver.ts:60` does. `newRun` wraps the missing file's error with
  `%w`, so `errors.Is(err, fs.ErrNotExist)` tells it apart.
- [impl] `mise run check` runs `go mod tidy -diff` first, so an untidy
  `go.mod` fails the check instead of going unnoticed.
- [impl] The drawer refresh rebuilds the header and the active tab's list
  and leaves the open doc or log view alone, as the reference's `renderTab`
  does ("the list is rebuilt where the reader left it, the view stays").
  The log view keeps its own follow poll. It lives inside the drawer, so it
  stops when the drawer closes.
- [impl] `hx-disinherit="hx-swap"` on `#board` fixes "Read why" and "Open
  logs" at the cause: the board's `outerHTML` swap no longer reaches the
  controls inside it.
- [impl] Polls skip unchanged answers with a `sig`: a short hash of the
  data a polled fragment shows. The poll sends it back, and the server
  answers `204 No Content` while it still matches. htmx 2 swaps nothing on
  a 204 by default. This is the server-side form of the reference's
  `cached()` and `drawer.sig` (`dashboard.html:1081`, `:1329`) and needs no
  new library. idiomorph would be a new vendored dependency nobody
  approved.
- [impl] When a poll does change something, focus comes back through
  htmx's own restore by `id`, so every focusable control in a polled
  region gets an id unique in the page. Ids reuse the `actions` template's
  `t`/`d` prefix, plus `c` for cards.
- [impl] The drawer poll replaces only the children of `#drawer-list`, so
  the scrolling element stays and keeps its offsets without JS.
- [impl] A drawer GET that carries `sig` is a poll: it builds the header
  and the list, never the pane. The log view keeps its own follow poll.
- [impl] The drawer root names its job in `data-drawer`, and `scan()`
  reads only `#board [data-job]`, so only cards and tickets count as jobs.
- [impl] Chips are `badge badge-sm badge-soft` in the existing verdict
  tones, like the card's "waiting" badge. Pending is `badge-dash`, which
  stands in for the reference's dashed border. The judge's chip is
  `font-bold`.
- [impl] `colorRule` takes the environment lookup, so the table tests the
  step from the environment to the rule. `UseColor` passes `os.LookupEnv`.
- [impl] The dashboard proof is its own task (T16). T15's fixes plus about
  twenty screenshots don't fit one builder's 30-minute window. A second
  builder also checks the fixes in the browser on the way.
- [impl] The drawer's data holds no field computed from the clock. `view`
  builds what the board and the drawer both show, and a board-only step
  adds the ages (`Ago`, `Waited`, `WaitedAt`). That fixes the cause, the
  drawer carrying the card's ages, instead of zeroing them before the
  hash. Fields the drawer doesn't render but that change only with the
  job (chips, running agents) stay in its `sig`, as the reference's
  `drawer.sig` hashes the raw job (`dashboard.html:1329`).
- [impl] One `title` template serves the full page and the board's OOB
  answer, so the first render and a poll write the same title.
- [impl] The pick is revealed only after a swap into `#drawer` (open, "Read
  why", "Open logs", a tab click). Polls swap into `#drawer-list`, so they
  leave the reader's scroll alone, as the reference's `renderTab` does
  (`dashboard.html:1378-1393`).
- [impl] The proof of criteria 15 and 16 is retaken in full by a second
  builder (T18), as in trip 3: both criteria change, and their proof is
  about thirty files.
- [impl] Raw HTML is escaped by a goldmark node renderer for
  `ast.KindRawHTML` and `ast.KindHTMLBlock` that wins over the HTML
  renderer's own, and unsafe links are unwrapped in the existing `links`
  transformer. No new dependency, and `html.WithUnsafe` stays unset. A
  hand-written sanitiser is what the design rejected.
- [impl] An HTML block renders as one `<p>` of its escaped source: the
  reference rendered such lines as a paragraph of text.
- [impl] The drawer's job, picks and last tab live in `app.js`, as the
  reference's `drawer.id`, `drawer.pick` and `drawer.tab` did
  (`dashboard.html:1285,1294-1320`). The server already honours `pick`.
- [behaviour] An action that gets no answer toasts `Not done` with
  `<action> <id>: can't reach the dashboard`, next to the refused action's
  `Not done` toast. Only the four POST actions (approve, retry, feedback,
  discard) get it. A GET that gets no answer (a card, a tab, "Read why")
  still shows only the red "Reconnecting…" dot: the finding and the design
  name actions, so this is the narrowest reading.
- [impl] Criteria 29 to 31 are new instead of changes to 16 and 17, so the
  proof of 16 and 17 stays valid and only the new behaviour is captured.
- [impl] One task (T19) fixes the three findings and takes their proof:
  about six screenshots, against about thirty for T18.
- [impl] `safeHref` judges a link's destination after the same three steps
  goldmark runs when it writes the href (`util.UnescapePunctuations`,
  `util.ResolveNumericReferences`, `util.ResolveEntityNames`, as in
  `util.URLEscape(…, true)`). The node keeps its raw destination unless
  `rewrite` replaces it, so goldmark still resolves it exactly once. That
  fixes the cause, a check on text other than what is written, as the
  reference's `safeHref` checked the text it then escaped
  (`dashboard.html:535-539,562`). Storing the resolved form would let
  goldmark resolve it a second time (`/&amp;#x2F;x` → `/&#x2F;x` → `//x`).
- [impl] `rewrite` builds the file URL from the resolved destination, for
  links and images alike, so the file endpoint gets the path the author
  meant. Its output is query-escaped, so goldmark's own pass leaves it as
  it is.
- [impl] Every link the transformer keeps opens in a new tab, `#frag`
  included: the reference's `inline()` gave every link
  `target="_blank" rel="noopener noreferrer"` (`dashboard.html:562,566`),
  and one rule needs no exception.
- [impl] One task (T20) fixes both link findings and takes the stale and
  missing proof: a small change to one file and its test, plus about ten
  proof files.
- [impl] `safeHref` takes `mailto:`, in any case, followed by at least one
  character and no space, next to http(s), relative and `#`. That is the
  option the human picked (trip-6 question 1, `feedback-1.md`), and every
  other scheme stays refused. `[text](mailto:…)` and `<mailto:…>` link
  through the same rule, as the requirements' Decisions record.
- [impl] An email autolink is judged as goldmark writes its href:
  `mailto:` plus the address (`renderAutoLink`, goldmark v1.8.7
  `renderer/html/html.go:513-517`). This keeps T20's rule, a check on the
  text that is written.
- [impl] A `mailto:` link gets `target="_blank" rel="noopener noreferrer"`
  like every kept link: one rule, and a browser that hands `mailto:` to a
  web mail site opens it in a new tab instead of leaving the board.
- [impl] The demo's email sits in `dark-mode`'s tech discovery, as a
  second Risks bullet with a bare address and an `<…>` one: the validators
  already open that doc for criterion 29, and the bullet leaves 29's
  checks true. T21 retakes 29's doc screenshot, which then shows the new
  bullet.
- [impl] Criterion 32 is new instead of a change to 29, so 29's other proof
  stays valid.
- [impl] One task (T21) makes the change and takes its proof: a few lines
  in one file, its test, one seed line, one README line, and about eight
  proof files.
- [behaviour] This job's docs leave the branch, but the TS factory driving
  the job puts some back before the merge. T23 drops all five with
  `git rm -r --cached docs/`. After the build, the TS factory's test
  planning commits `docs/test-plans/rewrite-factory-golang.md` again
  (`testPlanning` → `writeDoc` → `commitDoc`, `stages.ts:100-110,341-345`
  on `origin/main`), and any later planning run commits the spec,
  requirements and design again (`stages.ts:267`). Stopping that means
  changing the TS factory on main, which builders may not touch. So
  criterion 37 allows the test plan, the "Before merging" note
  (requirement 19) tells Marco to delete whatever is left, and the spec of
  any later trip drops the docs again. The TS factory's PR status block
  links each doc on the branch (`stages.ts:477` on `origin/main`); those
  links 404 once a doc leaves the branch.
- [impl] T23 uses `git rm -r --cached`, not `git rm`: the TS factory hands
  every later role the docs by their worktree paths (the `Docs:` line), and
  the reviewers, judges, test planner and validators read them there.
- [impl] T23 runs last, so no builder in this run works with the docs
  untracked. Every builder commits only the files it changed, by name, so
  the untracked copies are never added back by accident.
- [impl] If `origin/main` moves before the job ends, the TS factory's
  rebase replays the commits that added the docs, and git refuses to write
  over the untracked copies; the TS factory then starts its resolver.
  Today `origin/main` is `f7fb2cf`, the merge base, so the rebase has
  nothing to replay.
- [impl] `Rebase` tells a conflict by git's state, not its words: a rebase
  in progress (`rebase-merge` or `rebase-apply` at
  `git rev-parse --git-path`) with unmerged paths
  (`git diff --name-only --diff-filter=U`). The review suggested `CONFLICT`
  in the output or `.git/rebase-merge`. git translates the `CONFLICT`
  lines, and `.git` is a file in a linked worktree, which is where the
  factory rebases.
- [behaviour] A rebase that stops with no unmerged paths is aborted and
  returned as an error, so the job stops for the human with git's message
  instead of starting the resolver on something it can't resolve. A rebase
  that fails before it starts (a dirty tree, a missing ref) has nothing to
  abort and is returned as an error the same way, as the review asks.
- [impl] The `Repository not found` case uses a runner that wraps
  `proc.RealRunner` and fakes only `git push origin --delete`: a local bare
  origin can't answer with GitHub's message, and the rest of the case stays
  real git.
- [impl] `branchNotFound` keeps `not found`: it matches `git branch -D`, a
  local command that never talks to a remote. The review names only
  `remoteGone`.
- [impl] Item 5 gets a comment, as the review asks, and the exemption
  stays: only `Discard` passes a `factory-proof/` name
  (`internal/app/discard.go:52`), built from a job id already validated,
  and `pushProof` pushes the proof ref without `Push`.
- [impl] One backend task (T22) takes items 2 to 5: one file and its new
  test file, one specialist. It retakes criterion 22's proof, since the
  new tests change what `go test` prints.
- [impl] PR #5 is pinned at `8f48079`, its only commit and its head when
  this spec was written. A later push to that branch is not in scope.
- [impl] PR #5 is ported, not merged: T9 deleted the two files its commit
  changes besides the roles, and the factory's rebase stage would replay
  that commit and conflict on them.
- [impl] The scratch folder is `<script>.tmp`, next to the run script in
  `.factory/jobs/<id>/run/`, as PR #5 names it (`${req.scriptFile}.tmp`).
  `KillAgents` and `nextAttempt` read only `.pid` and `.task.md` names
  there (`internal/proc/spawn.go:95-106`,
  `internal/driver/agents.go:262-277`), so a folder next to them is safe.
- [impl] The grill gets a scratch folder too: `InlineSpawner.Start` uses
  the same `WriteRunScript` (`internal/proc/script.go:72`), as PR #5's one
  `writeRunScript` does.
- [behaviour] A killed or timed-out agent leaves its scratch folder in
  `.factory/jobs/<id>/run/`: `Kill` sends SIGTERM to the script's process
  group, so bash dies before its `rm -rf` line. PR #5 behaves the same, and
  the feedback asks to carry PR #5, not to extend it.
- [impl] T25 also drops this job's docs from the index again, in its own
  commit: the TS factory commits the spec, requirements and design after
  this planning run, and criterion 37 must hold when the build ends.
- [impl] Two tasks: T24 is Go (backend), T25 is role and README text plus
  the docs drop (general). T25 runs last and retakes criterion 22's proof,
  since the roles are embedded in the binary and read by its tests.

## Tasks

### T1: Merge main and set up the Go module and toolchain
- Specialist: general
- Files: `go.mod`, `go.sum`, `mise.toml`, `.golangci.yml`,
  `cmd/factory/main.go`, `internal/cli/root.go`, `assets.go`, repo-root
  `lefthook.yml`
- Pattern: CLI entry: new: a thin `main` that calls
  `os.Exit(cli.Execute(ctx, args, stdout, stderr))` (design §3, §5,
  `stow/claude/.claude/skills/go-service-setup/SKILL.md`); toolchain: new:
  mise tasks plus golangci-lint v2 plus lefthook (design §10)
- Does:
  - Run `git fetch origin && git merge origin/main -m "enh: merge main at f7fb2cf"`.
    Never rebase (design §0). The merge is clean, since the branch only
    adds `docs/` files.
  - Create the module per design §2 and §10: `go.mod` with
    `module github.com/marco-souza/nixos/stow/factory`, `go 1.27.4`, and
    cobra.
  - `mise.toml`: `[tools]` pins `go = "1.27.4"`, `golangci-lint` and
    `lefthook` to exact versions (`mise latest`: 2.15.0 and 2.2.4). Add the
    `install` and `check` tasks exactly as design §10 has them
    (`FACTORY_BIN_DIR`, build to `.factory.new`, then `mv -f`, with
    `CGO_ENABLED=0`).
  - `.golangci.yml` v2 per design §10: `standard` plus the listed linters,
    gosec G204 and G304 excluded with a comment, and gofumpt and goimports
    with `local-prefixes` set to the module path.
  - Repo-root `lefthook.yml`: the three jobs of design §10.
  - `assets.go` (`package factory`) embeds `roles/*.md` as `Roles fs.FS`.
  - `internal/cli/root.go`: `Execute` builds the cobra root with
    `SilenceUsage` and `SilenceErrors`, and the persistent `--repo` flag.
    Errors print as `factory: <msg>` in red.
  - Check with `go build ./...`, `mise run check`, `lefthook validate` and
    `lefthook run pre-commit --all-files --no-auto-install --no-stage-fixed`.
    If mise refuses the untrusted `mise.toml`, run `mise trust` on that file
    only. Never run `lefthook install`.
  - Leave the TS files in place: later tasks port from them, and T9 removes
    them.
- Done when: acceptance criteria 1, 2

### T2: Port config, job state and the state machine
- Specialist: backend
- Files: `internal/config/config.go`, `internal/config/config_test.go`,
  `internal/job/job.go`, `internal/job/paths.go`, `internal/job/lock.go`,
  `internal/job/ids.go`, `internal/job/job_test.go`,
  `internal/machine/machine.go`, `internal/machine/machine_test.go`
- Pattern: persistence: new: JSON to `<file>.tmp`, then rename (design §3),
  ported from `src/job.ts` `saveJob`; errors: new: typed errors matched with
  `errors.As` (design §3); state: new: by-value functions over `Clone()`
  (design §3 Concurrency); tests: new: stdlib `testing` table tests
  (design §10)
- Does:
  - `config`: port `src/config.ts` and `config.json` per design §7 and Data.
    - `Defaults()` is today's `config.json` minus `docs` and
      `docsCommitType`.
    - `Load(repo)`: defaults to a map, deep-`merge` the `.factory.json`
      object, then decode strictly with `DisallowUnknownFields`, then
      validate validators, `defaultHarness` and tiers.
    - `RoleOverride` has only `tier` and `timeoutMin`.
  - `job`: port the pure parts of `src/job.ts`, `src/paths.ts`,
    `src/lock.ts` and `src/ids.ts` per the design's Data section.
    - `Job` v3 adds `Harness`. `Load` rejects any version but 3, and `List`
      skips such files.
    - `Clone()` deep-copies `Trips` (with their maps and `Built`),
      `Decisions`, `Running` and `Discovery`.
    - `Paths` gains `DocsDir` and `Doc(kind)` (`<jobDir>/docs/<kind>.md`).
    - `Lock` uses `O_EXCL` and takes over a dead pid's lock (EPERM counts
      as alive).
    - `TakenIDs` is the job folder names plus the reserved `jobs` and
      `archive`. It no longer scans a requirements folder.
  - `machine`: port `src/machine.ts`. `Route` and `Apply` take `job.Job` by
    value, start with `in.Clone()`, and never touch the input.
    `CommandError` is a type.
  - Tests:
    - `machine_test.go` ports every case of `machine.test.ts`, named after
      it, with tables where the reference uses `test.each`.
    - `config_test.go` holds the `TestLoad` table of criterion 3.
    - `job_test.go` covers `Clone` independence, the save/load round trip,
      the v2 rejection, `TakenIDs`' reserved names and the dead-pid lock
      takeover.
- Done when: acceptance criteria 3, 4

### T3: Port handoff, harness and roles, ui and tail
- Specialist: backend
- Files: `internal/handoff/handoff.go`, `internal/handoff/handoff_test.go`,
  `internal/harness/role.go`, `internal/harness/harness.go`,
  `internal/harness/command.go`, `internal/harness/playwright.go`,
  `internal/harness/command_test.go`, `internal/ui/ui.go`,
  `internal/ui/prbody.go`, `internal/ui/ui_test.go`, `internal/tail/tail.go`,
  `internal/tail/tail_test.go`
- Pattern: errors: `internal/machine/machine.go` (`CommandError` style);
  tests: `internal/machine/machine_test.go`; embedded data: `assets.go`
- Does:
  - `handoff`: port `src/handoff.ts`. `OutputPath` puts the five docs at
    `paths.Doc(kind)` (`requirements`, `tech-discovery`, `design`, `spec`,
    `test-plan`). The output checks and parsers keep the reference rules.
  - `harness`: port `src/roles.ts` and `src/harness.ts` per design §4 and
    §6.
    - `LoadRole(fs.FS, name)` joins the includes.
    - `Resolve(role, job.Harness, cfg)` takes the harness only from the
      job. No browser forcing and no per-role harness. The model comes from
      `cfg.Models[harness][tier]`, and the timeout from
      `roles.<name>.timeoutMin`, else `timeoutsMin[tier]`.
    - `TaskPrompt` writes the reference lines. `Docs:` holds absolute
      `<jobDir>/docs/<kind>.md` paths.
    - `Command` builds the claude and pi command lines. For browser roles
      it writes `run/playwright.mcp.json` (claude) or `run/playwright.pi.js`
      (pi, `exposure: "direct"`) with mode `0600`, from the one
      `Playwright` value and `PlaywrightTools`.
    - `command_test.go` holds the `TestCommand` cases of criterion 5.
  - `ui`: port `src/ui.ts` and the pure parts of `src/prbody.ts`:
    `WhatFor`, `NextHint`, `StatusTable`, `Steps`, `Paint`, `Ago`,
    `Headline`, `RenderStatus`, `MergeStatus`, `MergeDecision`,
    `InitialBody`, `ProofCoverage`.
    - `RenderStatus(job, cfg, docs)` prints repo-relative doc paths as code
      spans, with no links.
    - `InitialBody` reads "_Work in progress by the factory. Commits land
      here as they are pushed._"
    - `Headline` returns a reason's first line. Test both, `Headline` with
      a multi-line reason.
  - `tail`: port `src/tail.ts`: the claude `stream-json` and pi
    `--mode json` formatters, `LastTool`, and the
    `NO_COLOR`/`FORCE_COLOR`/TTY rules. Test one sample stream per harness.
- Done when: acceptance criterion 5

### T4: Port processes and git, and add the git test kit
- Specialist: backend
- Files: `internal/proc/runner.go`, `internal/proc/exiterror.go`,
  `internal/proc/spawn.go`, `internal/proc/script.go`,
  `internal/proc/notify.go`, `internal/proc/spawn_test.go`,
  `internal/proc/proc_test.go`, `internal/git/git.go`,
  `internal/git/github.go`, `internal/testkit/gitenv.go`,
  `internal/testkit/repo.go`, `internal/testkit/testkit_test.go`
- Pattern: external commands: new: `proc.Runner.Run(ctx, argv, Opts) (Result, error)`
  with `proc.Check` (design §3), ported from `src/exec.ts`; processes: new:
  `Setsid` plus a `Wait` goroutine (design §3 Processes); failure reasons:
  new: `proc.ExitError` with a 20-line tail (design §3); git test isolation:
  new: `testkit.ClearGitEnv` in `TestMain` (design §10)
- Does:
  - `proc` (design §3):
    - `Runner` and the real runner, which fills `Combined` in write order.
    - `ExitError{Cmd, Code, Tail}`: the last 20 non-empty lines, one
      constant, and `Error()` = summary line, blank line, tail.
    - `ProcessSpawner` (`//go:build unix`): `bash <script>` with
      `SysProcAttr{Setsid: true}`, `<name>.pid`, `go cmd.Wait()`,
      `IsAlive` via `Kill(pid, 0)` (nil or EPERM is alive), and `Kill` as
      `Kill(-pid, SIGTERM)`.
    - `InlineSpawner`, the run-script writer, `WaitForFile`,
      `ReadExitCode` and `Shq`, ported from `src/spawn.ts` and
      `src/shell.ts`. The script pipes through `<Self> tail --format <h>`.
    - `Notify`: `osascript` on darwin, `notify-send` on linux, then the
      bell. It never errors.
  - `git`: port `src/git.ts` over `proc.Runner`. `GitError` goes; failures
    are `ExitError`s. Branch pushes never pass `--no-verify`, as today. Add
    `Ahead(worktree, base)` (`git rev-list --count origin/<base>..HEAD`).
  - `testkit` (design §10 "Git's environment"):
    - `ClearGitEnv()` unsets git's `--local-env-vars` list, kept as a
      constant.
    - `TempRepo(t)` makes a repo plus a bare `origin`, and fails at once
      while any of those variables is set.
    - `testkit_test.go` has a `TestMain` that calls `ClearGitEnv`, plus
      `TestTempRepo` and `TestGitEnvCleared` as design §10 describes.
  - Tests: `spawn_test.go` ports both `spawn.test.ts` cases. `proc_test.go`
    covers `ExitError` and `Notify` (criterion 6). Any package whose tests
    run git calls `testkit.ClearGitEnv()` in its `TestMain`.
- Done when: acceptance criteria 6, 7

### T5: Port the driver
- Specialist: backend
- Files: `internal/deps/deps.go`, `internal/driver/run.go`,
  `internal/driver/grill.go`, `internal/driver/step.go`,
  `internal/driver/agents.go`, `internal/driver/stages.go`,
  `internal/driver/hooks.go`, `internal/driver/pr.go`,
  `internal/driver/driver_test.go`
- Pattern: concurrency: new: a `run` struct with a mutex, `update` and
  `snapshot` (design §3 Concurrency); external commands:
  `internal/proc/runner.go`; failure reasons: `internal/proc/exiterror.go`;
  dependency injection: new: one `Deps` struct (design §3), in
  `internal/deps/deps.go`
- Does:
  - `deps.Deps`: the fields in design §3 (`Exec`, `Spawner`, `Git`, `GH`,
    `Roles`, `Self`, `CommandFor(role, files)` with the harness in `files`,
    `Notify`, `Now`, `Sleep`, `Log` (goroutine-safe), `Heartbeat`).
  - `driver`: port `src/driver.ts`, `src/stages.ts`, `src/hooks.ts` and
    `pushProof` from `src/prbody.ts` per design §4.
    - `Run` takes the lock, stops leftovers, steps until the job waits,
      then notifies. `GrillTurn` runs the headless grill with preflight
      inline.
    - Visit markers, reusable outputs, `<role>-<n>` attempts, the
      heartbeat, the 2 s done-file poll, tier timeouts and "window closed"
      detection port one to one.
    - `runAgents` starts every agent from the caller, waits on each in its
      own goroutine, and joins errors. `onResult` and heartbeats touch the
      job only through `update`.
    - No doc commits: `commitDoc`, the doc pushes, `alsoCommit` and
      `docLinks` go. Preflight only runs the access check.
    - `build` calls `ensurePR` after each push. `ensurePR` is a no-op while
      `Ahead` is 0, else it finds or creates the draft PR, then runs
      `prOpened` and `qaUrl`. When every task is done and `job.PR` is still
      empty, `build` fails with
      `build made no commits ahead of <base>: nothing to open a PR for`.
    - `updatePR` passes repo-relative paths of the docs that exist to
      `ui.RenderStatus`. One-line places use `ui.Headline(reason)`. The
      decision block fences the full reason.
    - `pushProof` keeps today's recipe and runs only in finalize. Its push
      is `git push --no-verify --force origin <sha>:refs/heads/factory-proof/<id>`.
    - Hooks run `bash -c` in the worktree with `JOB`, `PR`, `BRANCH` and
      `SHA`. `qaReady` polls until it passes or times out.
    - The driver keeps Go's default signal handling (design §3 Signals).
  - `driver_test.go` (fake `proc.Runner`):
    - `ensurePR` makes no gh call while `Ahead` is 0;
    - `pushProof`'s argv carries `--no-verify` and adds only the proof
      folder;
    - concurrent `update` calls don't race under `-race`.
- Done when: `go build ./... && go vet ./... && go test -race ./internal/driver/`
  pass. Criteria 9 to 13 are proven end to end by T7.

### T6: Port the operations and the cobra commands
- Specialist: backend
- Files: `internal/app/deps.go`, `internal/app/new.go`,
  `internal/app/answer.go`, `internal/app/status.go`,
  `internal/app/logs.go`, `internal/app/approve.go`,
  `internal/app/feedback.go`, `internal/app/unblock.go`,
  `internal/app/run.go`, `internal/app/discard.go`, `internal/cli/*.go`
  (one file per command), `cmd/factory/main.go`
- Pattern: CLI: `internal/cli/root.go` (from T1); dependency injection:
  `internal/deps/deps.go`; errors: `internal/machine/machine.go`
  `CommandError` and `job.LockError`, mapped in one place in `cli`
  (design §3 table)
- Does:
  - `app`: port the logic of `src/commands/*.ts` and `src/deps.ts`.
    - `MakeDeps(repo, inline)` builds the real set, with `Self` from
      `os.Executable()`.
    - `New`:
      - takes `Harness`, validated before anything is created;
      - names the branch with the job's harness (`nameBranch`), and claims
        the id with `TakenIDs` and `branchExists`;
      - runs `setup`; its failure reason is an `ExitError` tail;
      - rolls back on failure, then runs the first `GrillTurn`.
    - `Answer`, `Status`, `Logs` (`-f` follows until the done file),
      `Approve`, `Feedback`, `Unblock` and `Retry`/`Run` keep the reference
      behaviour. `Run` respawns `<Self> run <id> --here --repo <repo>`.
    - `Discard` confirms, takes `--yes`, refuses without a TTY, and
      archives to `.factory/archive/<id>-<ms>`.
  - `cli`: one cobra command per operation, plus hidden `tail --format`
    and `run --here`.
    - The `new`, `status`, `logs`, `approve`, `feedback`, `answer`,
      `unblock`, `run` and `discard` flags are in the design's API table.
    - Positionals before and after `--` join into one string.
    - `--repo` refuses a linked worktree.
    - `status <id>` prints the full multi-line reason. The table shows
      `ui.Headline`. `--json` prints v3 jobs plus `hint` and `whatFor`.
    - `!` lines stay warnings. Errors print as `factory: <msg>` and exit 1.
  - Don't add `dashboard` here (T8 does).
- Done when: `go build ./... && go vet ./...` pass, and
  `go run ./cmd/factory --help` lists every command but `dashboard`.
  Behaviour is proven by T7.

### T7: Add the fakes and port the end-to-end suite
- Specialist: backend
- Files: `internal/testkit/bins.go`, `internal/testkit/scenario.go`,
  `internal/testkit/clock.go`, `internal/testkit/fakeagent/main.go`,
  `internal/testkit/fakegh/main.go`, `internal/e2e/e2e_test.go`
- Pattern: tests: new: fake binaries built once in `TestMain` (design §10),
  with `internal/testkit/testkit_test.go` for `ClearGitEnv` in `TestMain`;
  external commands: `internal/proc/runner.go`
- Does:
  - `testkit`:
    - `BuildBins` runs `go build` once into a temp `bin/` for `factory`,
      `fake-agent` and `gh` (fakegh).
    - `Scenario` holds verdicts per role and visit in a JSON file.
    - `FakeClock` advances on `Sleep`.
  - `fakeagent`: port `src/__tests__/fixtures/fake-agent.ts`. Builders
    commit, validators write `proof/ac<k>-…`, the grill asks once and then
    writes the doc, and `sleepMs` drives the heartbeat. Output is claude
    `stream-json`. It reads the spec from the absolute `Docs:` path.
  - `fakegh`: state in `$FAKE_GH_DIR`, every call appended to
    `calls.jsonl`. It answers the calls listed in design §10, and any other
    call exits 1 and names itself.
  - `e2e_test.go`:
    - `TestMain` calls `ClearGitEnv`, then `BuildBins`. `gh` goes first on
      `PATH`, next to `claude` and `pi` stubs that exit 99. Hooks log to a
      file. The temp repo gets a `pre-push` hook that rejects
      `refs/heads/factory-proof/*`.
    - Port all 12 tests of `src/__tests__/e2e.test.ts`, named after them,
      with the assertions design §10 changes (criteria 10 to 12).
    - Add the harness tests (criterion 9), a no-commit build test
      (criterion 12) and the failure-tail test (criterion 13).
- Done when: acceptance criteria 8, 9, 10, 11, 12, 13

### T8: Rebuild the dashboard and the demo
- Specialist: frontend
- Files: `internal/dashboard/server.go`, `internal/dashboard/handlers.go`,
  `internal/dashboard/markdown.go`, `internal/dashboard/templates/*.html`,
  `internal/dashboard/web/app.css`, `internal/dashboard/web/daisyui.mjs`,
  `internal/dashboard/static/app.css`, `internal/dashboard/static/htmx.min.js`,
  `internal/dashboard/static/app.js`, `internal/dashboard/server_test.go`,
  `internal/cli/dashboard.go`, `internal/testkit/demo/main.go`,
  `internal/testkit/demo/seed.go`, `mise.toml`
- Pattern: HTTP server: new: `http.Server` with `ReadHeaderTimeout` and
  graceful `Shutdown` under `signal.NotifyContext`
  (`stow/claude/.claude/skills/go-service-setup/SKILL.md`, design §9); UI:
  new: `html/template` plus htmx 2, Tailwind 4 and daisyUI 5, with a small
  `app.js` (design §9); Markdown: new: goldmark GFM, safe defaults (design
  §9); operations: `internal/app/*.go`; errors: the design §3 table
- Does:
  - Build the server, routes and guards of design §9 and the API table:
    - `Serve(ctx, repo, port, deps)` listens on `localhost:<port>` and
      prints `http://localhost:<port>`. The mux is built in its own
      function.
    - The Host, Origin and `X-Factory` guards, the CSP and `no-store`
      headers.
    - `/jobs/{id}/doc` and `/jobs/{id}/file` go through
      `os.OpenRoot(jobDir)`.
    - POST handlers call `app.Approve`, `app.Retry`, `app.Feedback` and
      `app.Discard`, returning the board fragment, or the error message
      with 400, 409 or 500.
  - Build the UI of the design's UI section, at feature parity with the
    reference `dashboard.html`:
    - the header, "Needs you" with actions per kind, the board and the
      Show discarded toggle;
    - the drawer with its four tabs;
    - the `htmx-config` meta with `allowEval: false` and
      `includeIndicatorStyles: false`, and the indicator styles in
      `web/app.css`.
  - `app.js` does only what htmx can't: toasts on stage changes, browser
    notifications, keyboard shortcuts, keeping the selection, log
    auto-follow, and ⌘/Ctrl+Enter.
  - Vendor `htmx.min.js` (2.x) and `daisyui.mjs` (5.x) at pinned versions.
    Add `"github:tailwindlabs/tailwindcss" = "4.3.5"` and the `css` and
    `demo` tasks to `mise.toml` (design §10). Commit the built
    `static/app.css`.
  - `internal/cli/dashboard.go`: `factory dashboard [--port <n>]`, default
    8000, where 0 picks a free port.
  - `demo`: port `src/__tests__/fixtures/seed-demo.ts`. Seed a temp repo
    with jobs in every state, docs in `<jobDir>/docs/`, and a failure with
    a multi-line reason. Serve with fake deps: actions apply
    `machine.Apply` and save, and nothing is spawned. Leave out the tmux
    leftovers of `serve-demo.ts`. Flags: `-dir` and `-port`.
  - `server_test.go` (httptest) holds the cases of criterion 14.
  - Capture screenshots from `mise run demo` in a browser.
- Done when: acceptance criteria 14, 15, 16, 17

### T9: Remove the TypeScript package and update docs and skills
- Specialist: general
- Files: remove `src/`, `package.json`, `bun.lock`, `tsconfig.json`,
  `.gitignore`, `config.json`, `mcp/`, `dashboard.html` (module folder) and
  `stow/factory/.local/bin/factory`; edit `roles/_common.md`, `README.md`
  (module folder), repo-root `AGENTS.md`, repo-root `README.md`,
  `stow/claude/.claude/skills/factory/SKILL.md`,
  `stow/pi/.pi/agent/skills/factory/SKILL.md`
- Pattern: docs: new: the package README records the module's conventions
  (design §3, §11), and `AGENTS.md` `## Blueprint` points at it
- Does:
  - Delete the files above (design §1, requirement 3). Leave
    `docs/*/rewrite-factory-golang.md` alone.
  - `roles/_common.md`: replace "relative to the worktree" on the `Docs`
    line with "in the job folder" (design §11). No other role changes.
  - Both `factory` skills: "if `factory` is not found" says to run
    `mise run install` in `stow/factory/.local/share/factory`. The
    `/factory <feature>` row adds `--harness pi` when the user asks for pi.
  - `AGENTS.md`:
    - the changes of design §11;
    - the layout table names `lefthook.yml`;
    - Setup uses mise's Go and `mise run install`, and adds
      `lefthook install` and `mise run install` without `FACTORY_BIN_DIR`
      to the commands agents never run;
    - every `lefthook run` gets `--no-auto-install`;
    - the `stow/factory/` validation row is `mise run check` in the module
      folder, with known failures "none";
    - the demo is `mise run demo` on `localhost`;
    - a `## Blueprint` section points Go work in the module at the package
      README's conventions.
    - Don't touch the `task-pipeline` rows.
  - Repo-root `README.md` lines 23, 51 and 53 (at `f7fb2cf`): Go, installed
    with `mise run install`.
  - Rewrite the package `README.md` per design §11:
    - the commands with `--harness`;
    - the config keys and merge rule;
    - the state: docs in the job folder, the proof ref, the PR at the first
      build push;
    - browser roles on both harnesses, with the two pi notes and the manual
      pi check;
    - embedded roles, install (`FACTORY_BIN_DIR`), checks, tests
      (`ClearGitEnv` in `TestMain`) and the demo;
    - the design §3 conventions;
    - the switch-over steps.
  - Run the final checks from the module folder and the repo root:
    criteria 18 to 23. Install only into a temp `FACTORY_BIN_DIR`.
- Done when: acceptance criteria 18, 19, 20, 21, 22, 23

### T10: Run one real job end to end with the Go binary
- Specialist: general
- Files: none in the repo. Proof only.
- Pattern: none
- Does:
  - Work in `S=${TMPDIR:-/tmp}/factory-real-run`. If it already holds a job
    (an earlier attempt), resume that job with `factory status` and
    `factory run`, instead of starting over.
  - Build the binary:
    `FACTORY_BIN_DIR="$S/bin" mise run install` in the module folder. Build
    fakegh: `go build -o "$S/bin/gh" ./internal/testkit/fakegh`. Put
    `$S/bin` first on `PATH` and set `FAKE_GH_DIR="$S/gh"`.
  - Make the scratch repo `$S/repo` with a bare `$S/origin.git` as
    `origin`, one commit on `main`, a short `AGENTS.md` (a `bash -n`
    validation rule), and a `.factory.json` with
    `{"validators":["e2e"],"maxTrips":1,"models":{"claude":{"high":"sonnet"}}}`.
  - Start a tiny request with `factory new --repo "$S/repo" -- "add a hello.sh script that prints hello"`.
  - Answer each grill question with `factory answer <id> -- …`, as a human
    who wants exactly that script, deliverable `pr`, with access to `bash`
    only.
  - Poll `factory status <id>` every minute. Approve at human review, and
    approve or retry where a cap or env stop needs a human. Stop when it
    shows `done`.
  - Real `gh` must never run: check `command -v gh` resolves to `$S/bin/gh`
    before starting.
  - Capture criterion 24's checks into the proof folder. Keep local paths
    as they are, and include no tokens.
- Done when: acceptance criterion 24

### T11: Fix the backend findings
- Specialist: backend
- Files: `internal/driver/grill.go`, `internal/driver/run.go`,
  `internal/driver/driver_test.go`, `internal/tail/tail.go`,
  `internal/tail/tail_test.go`, `internal/ui/ui.go`, `internal/cli/root.go`,
  `internal/cli/shared.go`, `internal/cli/run.go`,
  `internal/cli/discard.go`, `internal/cli/tail.go`,
  `internal/job/paths.go`, `internal/config/config.go`,
  `internal/harness/harness.go`, `internal/app/new.go`,
  `internal/dashboard/handlers.go`, `internal/git/git.go`, `go.mod`,
  `go.sum`
- Pattern: typed errors: `internal/machine/machine.go` (`CommandError`,
  matched with `errors.As`); failure reasons: `internal/proc/exiterror.go`;
  output: `ui.Paint` over `UseColor` in `internal/tail/tail.go`; dependency
  injection: `internal/deps/deps.go` (a recording `Log` in tests); tests:
  `internal/machine/machine_test.go`
- Does:
  - Build judge finding 8 (`internal/driver/grill.go:33-36`): `GrillTurn`
    returns `&machine.CommandError{Msg: "no job <id> (see: factory status)"}`
    only when `job.json` is missing. `newRun` wraps the `os.Stat` error
    with `%w`, and `GrillTurn` picks it out with
    `errors.Is(err, fs.ErrNotExist)`. Every other `newRun` error
    (`config.Load`, `job.Load`) is returned as it is. Add
    `TestGrillTurnErrors` in `driver_test.go` (criterion 25).
  - Finding 9 (`internal/driver/run.go:156-166`): when `stop` finds the
    job waiting on a failure, it logs the full `j.Reason` (summary line
    plus tail) through `deps.Log` after the headline line, so a background
    driver's `logs/driver.log` holds it. The activity line from `note`
    keeps `ui.Headline` only. Add `TestStopLogsFullReason` (criterion 26).
  - Finding 10: one color rule, in `internal/tail/tail.go`:
    - `UseColor(w io.Writer) bool` applies the rule in Assumptions through
      a pure helper over the environment and `IsTerminal`.
      `IsTerminal(f *os.File) bool` is the module's only `ModeCharDevice`
      check. The formatter passes the writer it prints to.
    - `ui.Paint(c, s)` uses `tail.UseColor(os.Stdout)`. Add
      `ui.PaintTo(w, c, s)` for any writer.
    - `cli.Execute` (`root.go:23`) and `cli/run.go:34` print
      `factory: <msg>` with `ui.PaintTo(stderr, ui.Red, …)`. Discard's
      terminal check uses `tail.IsTerminal` on stdin and stdout. Delete
      `paint`, `useColor` and `isTerminal` from `internal/cli`.
    - Extend `TestUseColor` with the table of criterion 27.
  - Finding 11: each list once, exported by the package that owns it:
    - `job.DocKinds`, in `internal/job/paths.go` next to `Paths.Doc`,
      replaces `docKinds` in `internal/driver/run.go:245`,
      `internal/harness/harness.go:59` and
      `internal/dashboard/handlers.go:36-42`.
    - `internal/dashboard/handlers.go:227-228` use `handoff.Lenses` and
      `config.KnownValidators`.
    - `config.harnesses` becomes `config.Harnesses`, with
      `func (h Harness) Valid() bool`. Config validation,
      `internal/app/new.go:64`, `internal/harness/harness.go:29` and
      `internal/cli/tail.go:24` call `Valid`, and their messages list
      `config.Harnesses`.
  - Finding 12: run `go mod tidy`, so cobra and goldmark are the only
    direct requirements and `go mod tidy -diff` exits 0.
  - Finding 14: delete `Git.CommitPaths` (`internal/git/git.go:89-120`)
    and anything only it used.
  - `mise run check` in the module folder must pass. Save the proof of
    criteria 25 to 28.
- Done when: acceptance criteria 25, 26, 27, 28

### T12: Close the dashboard's parity gaps and retake its proof
- Specialist: frontend
- Files: `internal/dashboard/templates/board.html`,
  `internal/dashboard/templates/job.html`,
  `internal/dashboard/templates/drawer.html`,
  `internal/dashboard/templates/page.html`,
  `internal/dashboard/static/app.js`, `internal/dashboard/web/app.css`,
  `internal/dashboard/static/app.css`, `internal/dashboard/view.go`,
  `internal/dashboard/handlers.go`, `internal/dashboard/server_test.go`,
  `internal/testkit/demo/seed.go`
- Pattern: UI: `internal/dashboard/templates/*.html` with htmx, plus
  `internal/dashboard/static/app.js`; styles:
  `internal/dashboard/web/app.css`, built with `mise run css`; HTTP:
  `internal/dashboard/handlers.go`; tests:
  `internal/dashboard/server_test.go`. Parity is checked against
  `git show f7fb2cf:stow/factory/.local/share/factory/dashboard.html`.
- Does:
  - Build judge finding 1 (`templates/job.html:26-27`,
    `templates/board.html:4`): put `hx-disinherit="hx-swap"` on `#board`,
    so its `outerHTML` swap stops reaching the controls inside it. No
    per-button override. "Read why" and "Open logs" then fill `#drawer`
    and open it.
  - Finding 2 (`templates/drawer.html:23,26`): replace the Timeline-only
    poll with one poll on the open drawer:
    - one element of the drawer, not of a tab, GETs
      `/jobs/{id}?tab=<active tab>` every 2 s and on `actionDone` from the
      body (`handlers.go:636` already sends that trigger);
    - it swaps in `#drawer-head` and the active tab's list (give the
      Timeline list and the side `nav` one id, for example
      `#drawer-list`), and leaves `#view` alone;
    - `app.js` adds the reader's current pick to that request in
      `htmx:configRequest`, so the server marks the same item;
    - closing the drawer empties `#drawer`, so every poll inside it stops.
  - Finding 3 (`view.go:51-85`, `templates/job.html:1-17,42-55`): add the
    verdict chips row to running cards and tickets, ported from the
    reference's `chips()` and `chip()` (`dashboard.html:952-976`):
    - `review` with the lenses in `handoff.Lenses` order, then the build
      judge; once validation has started, `validation` with
      `config.KnownValidators`, then the validation judge;
    - `pending` while that judge's stage runs;
    - the short names `prod`, `sec` and `cap`; the marks ✓ (PASS,
      APPROVE), ✗ (CHANGES, FAIL), ! (ENV, ESCALATE) and … (pending); a
      `title` of `<name>: <verdict>`; color from the existing verdict
      tones;
    - none on done or discarded cards.
    Make sure the demo seed has a running job in review and one in
    validation, each with some verdicts in. Add `TestBoardChips`.
  - Finding 4 (`templates/job.html:24`): the Discard confirm tests
    `$.Job.PR`, not `PRNumber`, and reads as criterion 17 says, with the
    PR number and the branch. Add `TestDiscardConfirm`, with and without a
    PR.
  - Finding 5 (`static/app.js:38-48`, `templates/drawer.html:18`):
    - `setDrawer(true)` remembers the opener's element id (`t-<id>` or
      `c-<id>`). On close, focus goes to the element that has that id now,
      else to the first `[data-card]` of the same job;
    - after a drawer swap from a tab click, focus moves to the active tab;
    - ←/→ on a focused tab click the next or previous tab, wrapping
      (reference `dashboard.html:1563-1569`). Handle them before the
      keydown handler returns early for an open drawer.
  - Finding 6 (`web/app.css:221`): give `.md` `font-size: 14px`, so its
    body sits under `h1` 20px, `h2` 16px and `h3` 14.5px. Rebuild
    `static/app.css` with `mise run css` and commit it.
  - Finding 7 (`templates/page.html:48`): give the help's modifier `kbd`
    the `mod` class, so `applyMod` sets it, and drop the unused
    `id="mod-key"`.
  - `go test -race ./internal/dashboard/` and `mise run check` must pass.
  - Retake the proof of criteria 15, 16 and 17 from `mise run demo` in a
    browser, replacing the stale screenshots in the proof folder.
- Done when: acceptance criteria 15, 16, 17

### T13: Fix the package README, guard tidiness, and retake the toolchain proof
- Specialist: general
- Files: `mise.toml`, `README.md` (module folder), repo-root `AGENTS.md`
- Pattern: docs: the module's `README.md` conventions, pointed at by
  `AGENTS.md` `## Blueprint`; toolchain: the `mise.toml` tasks
- Does:
  - Build judge finding 13 (`README.md:204`): the "Dependency injection"
    convention names `deps.Deps` (in `internal/deps`, built by
    `app.MakeDeps`), not `app.Deps`.
  - The "Output" convention says color has one rule, `tail.UseColor(w)`,
    reached through `ui.Paint` and `ui.PaintTo` (T11, finding 10).
  - The cause of finding 12: the `check` task in `mise.toml` runs
    `go mod tidy -diff` first. The README's checks line (`README.md:180`)
    and `AGENTS.md`'s `stow/factory/` validation row (line 63) name it.
    Don't touch the `task-pipeline` rows.
  - In the module folder, run `mise run check`,
    `go test -race -count=1 ./...` and the commands of criteria 2 and 23.
    Retake the proof of criteria 2, 22 and 23, replacing the stale files.
- Done when: acceptance criteria 2, 22, 23

### T14: Make the color and grill-error tests prove their criteria
- Specialist: backend
- Files: `internal/tail/tail.go`, `internal/tail/tail_test.go`,
  `internal/driver/driver_test.go`
- Pattern: output: the one color rule, `tail.UseColor` in
  `internal/tail/tail.go`; tests: stdlib table tests as in
  `internal/machine/machine_test.go`
- Does:
  - Trip-2 build judge finding 3, `TestUseColor`
    (`internal/tail/tail_test.go:143-144`, `internal/tail/tail.go:31-45`):
    - the pure helper reads the environment itself:
      `colorRule(lookup func(string) (string, bool), terminal bool) bool`.
      `UseColor` passes `os.LookupEnv`. The rule stays as in Assumptions;
    - each table row gives its variables as a map, read through a lookup
      over that map, plus whether the writer is a terminal. Cover the rows
      of criterion 27, including `NO_COLOR` set to `""` on a terminal (no
      color) and `FORCE_COLOR=0` with `NO_COLOR=""` on a terminal (no
      color);
    - confirm that the empty-`NO_COLOR` row fails when the helper reads
      `NO_COLOR` as a non-empty value. Try it locally, then restore the
      code. Don't commit the mutation.
  - Finding 3, `TestGrillTurnErrors`
    (`internal/driver/driver_test.go:199-202`): the config case asserts
    that the error holds both `filepath.Join(repo, ".factory.json")` and
    `unknown field "nope"`, and no `no job`.
  - `mise run check` in the module folder must pass. Retake the proof of
    criteria 25 and 27, replacing the stale files.
- Done when: acceptance criteria 25, 27

### T15: Stop false toasts, keep focus and scroll across polls, make chips badges
- Specialist: frontend
- Files: `internal/dashboard/templates/board.html`,
  `internal/dashboard/templates/drawer.html`,
  `internal/dashboard/templates/job.html`,
  `internal/dashboard/static/app.js`, `internal/dashboard/web/app.css`,
  `internal/dashboard/static/app.css`, `internal/dashboard/view.go`,
  `internal/dashboard/handlers.go`, `internal/dashboard/server_test.go`,
  `internal/testkit/demo/seed.go` (only if a check below needs a seeded
  case), `README.md` (module folder)
- Pattern: UI: `internal/dashboard/templates/*.html` with htmx 2, plus
  `internal/dashboard/static/app.js`; UI building blocks: daisyUI `badge`,
  as the "waiting" badge in `internal/dashboard/templates/job.html:9`;
  styles: `internal/dashboard/web/app.css`, built with `mise run css`;
  HTTP: `internal/dashboard/handlers.go`; tests:
  `internal/dashboard/server_test.go`. Parity is checked against
  `git show f7fb2cf:stow/factory/.local/share/factory/dashboard.html`
  (`:1081` cards rebuilt only when they change, `:1329` `drawer.sig`,
  `:1378-1386` the list rebuilt where the reader left it).
- Does:
  - Trip-2 build judge finding 1 (`templates/drawer.html:1`,
    `static/app.js:58-76`):
    - `scan()` walks only `#board [data-job]`;
    - the drawer root names its job in `data-drawer="<id>"`, not
      `data-job`, and `setDrawer` reads that for its fallback focus
      target;
    - with a drawer open and no stage change, no toast and no notification
      fire.
  - Finding 2 (`templates/board.html:4`, `templates/drawer.html:2`,
    `handlers.go:151-175`): one mechanism for both 2 s polls.
    - Skip unchanged answers:
      - `boardView`, and the drawer's header-and-list data, get a `Sig`: a
        short hex hash (stdlib `hash/fnv` or `crypto/sha256`) of the data
        the fragment shows. Leave out the `OOB` flag and `Sig` itself, so
        a full render and a poll of the same state agree;
      - `#board` polls `hx-get="/board?sig={{.Sig}}"`;
      - a `/board` or `/jobs/{id}` GET whose `sig` equals the current one
        gets `204 No Content` with an empty body. The guard middleware
        still sets its headers. htmx 2 swaps nothing on a 204, so the DOM,
        focus and scroll stay;
      - the Show discarded toggle, tab clicks, "Read why", "Open logs" and
        the action responses send no `sig`, so they always get the
        fragment.
    - The drawer poll builds no pane:
      - move `#drawer-poll` into `#drawer-head`, with
        `hx-get="/jobs/<id>?tab=<tab>&sig=<sig>"`,
        `hx-target="#drawer-list"`, `hx-swap="innerHTML"` and the same
        trigger. Drop its `hx-select` and `hx-select-oob`;
      - a drawer GET that carries `sig` is a poll. The handler builds the
        header and the active tab's list only, with no `openPane` and no
        `logPane`. It renders the list's children, plus `#drawer-head`
        with `hx-swap-oob="true"`, which brings the poll element back with
        the new `sig`;
      - `app.js` still adds the reader's pick in `htmx:configRequest`.
    - Keep scroll: `#drawer-list` is one stable element per tab, and the
      poll replaces only its children. On Docs, Trips and Logs it is
      `nav.side`, the scroller (sideways on phones). On Timeline it is a
      wrapper around the `ol` or the blank line. The scroller is never
      replaced, so its offsets stay with no JS.
    - Keep focus: htmx restores focus by `id` after main and OOB swaps.
      Every enabled focusable element in `#board`, `#drawer-head` and
      `#drawer-list` gets an id unique in the page:
      - actions: `<p>-<action>-<id>` (`approve`, `retry`, `discard`, `pr`,
        `why`, `logs`), and `<p>-send-<id>` on the feedback submit, where
        `<p>` is the `t` or `d` prefix the `actions` template already
        takes;
      - links: `c-link-pr-<id>` and `c-link-qa-<id>` on cards, and
        `d-link-pr-<id>` and `d-link-qa-<id>` in the drawer header;
      - `t-details-<id>` on the failure ticket's `summary`;
      - `pick-<path or log name>` on enabled picks;
      - cards, tickets, feedback boxes and the toggle keep their ids.
    - No focus or scroll code per control in `app.js`, and no new vendored
      library.
    - Add to `server_test.go`:
      - `TestPollSig`. On `/board`, the `sig` taken from the page gets 204
        with an empty body and the CSP header; after a job's `job.json`
        changes stage, the old `sig` gets 200 and the new stage. On
        `/jobs/{id}?tab=logs`, the poll's `sig` and pick get 204; after a
        new log file appears, the answer is 200 with the new log in the
        list and `#drawer-head` marked `hx-swap-oob`, and with no
        `id="view"` and none of the picked log's lines;
      - `TestControlIDs`. In the `/board` fragment, and in the drawer
        fragment on each tab, for jobs that cover a review ticket with a
        PR, an env ticket and a failure ticket with details: every
        `<button`, `<a `, `<summary`, `<textarea` and `<input` tag that
        isn't `disabled` has an `id`, and no id repeats across the board
        plus one drawer. A regexp over the tags is enough.
  - Finding 4 (`web/app.css:167-179`, `templates/job.html:1`): chips are
    daisyUI badges, like the card's other badges:
    - `badge badge-sm badge-soft`, plus `badge-success`, `badge-warning`
      or `badge-error` from the verdict's existing tone;
    - `badge badge-sm badge-dash` while pending, and `badge-ghost` for an
      unknown verdict;
    - `font-bold` on the judge's chip;
    - write each class name in full in Go or the templates, so Tailwind
      finds it (`web/app.css` sources `../*.go` and `../templates`);
    - delete the `.chip` rules. Rebuild `static/app.css` with
      `mise run css` and commit it;
    - extend `TestBoardChips` to assert the classes per tone, pending and
      judge.
  - Package `README.md`, the "Dashboard" convention: add the poll rule (a
    polled fragment carries a `sig`, and the same `sig` gets a 204; every
    focusable control in a polled region has an id unique in the page; a
    poll list swaps its children), and say that small labels such as
    verdict chips are daisyUI badges.
  - Check in a browser against `mise run demo` that findings 1 and 2 are
    gone: no toast with a drawer open for 10 s; 204 polls while nothing
    changes; focus on a pick and on a ticket's Read why survives a
    changing poll; the Trips strip at 390 px keeps its scroll.
  - `go test -race ./internal/dashboard/`, `mise run check` and
    `go test -race -count=1 ./...` in the module folder must pass, and
    `mise run css` must leave `static/app.css` unchanged after the commit.
    Retake the proof of criteria 14 and 22, replacing the stale files.
- Done when: acceptance criteria 14, 22, and the Go tests of criteria 15,
  16 and 17 (`TestBoardChips`, `TestPollSig`, `TestControlIDs`,
  `TestDiscardConfirm`) and their `grep` checks pass. T16 takes their
  browser proof.

### T16: Retake the dashboard proof
- Specialist: general
- Files: none in the repo. Proof only.
- Pattern: none
- Does:
  - Trip-2 build judge finding 5: take every item on the `Proof:` lines
    of criteria 15, 16 and 17 after T15, from a demo built from HEAD. Run
    `mise run demo` in the module folder, or
    `go run ./internal/testkit/demo -port <free port>` when 8000 is taken.
    Never use the factory's Target or any other server that was already
    running. Before you start, check that the page is current: the verdict
    chips carry the `badge` class, and the drawer root has no `data-job`.
  - No screenshot may show a toast that its criterion doesn't expect.
  - Replace every old `ac15-*`, `ac16-*` and `ac17-*` file in the proof
    folder.
  - How to set up the harder items:
    - write a doc or a log while the drawer is open: write the file into
      the demo repo's job folder (start the demo with `-dir <folder>` so
      you know where it is);
    - the 390 px shots: resize the browser to 390 px wide;
    - help on Linux: an init script that sets `navigator.platform` to
      `Linux x86_64` before the page loads, then reload;
    - notifications: grant the permission in the browser context, or stub
      `window.Notification` with an init script that counts calls. Open a
      waiting job's drawer, wait 10 s, and record the count;
    - the network list: the browser tool's request list.
  - Change no code. If a check fails, record what you saw in the proof
    file and in your build notes.
- Done when: acceptance criteria 15, 16, 17

### T17: Keep the drawer's sig off the clock, count in the first title, reveal the pick
- Specialist: frontend
- Files: `internal/dashboard/view.go`, `internal/dashboard/handlers.go`,
  `internal/dashboard/templates/page.html`,
  `internal/dashboard/templates/board.html`,
  `internal/dashboard/static/app.js`, `internal/dashboard/server_test.go`
- Pattern: polls: the `sig` rule of the package `README.md` "Dashboard"
  convention (`README.md:233-237`), with `sigOf` in
  `internal/dashboard/view.go`; UI: `internal/dashboard/templates/*.html`
  with htmx 2, plus `internal/dashboard/static/app.js`; tests:
  `internal/dashboard/server_test.go`, with `testkit.FakeClock`
  (`internal/testkit/clock.go`) as a clock the test moves. Parity is
  checked against
  `git show f7fb2cf:stow/factory/.local/share/factory/dashboard.html`
  (`:1136` the title, `:1329` `drawer.sig`, `:1392,1403-1410`
  `revealPick`).
- Does:
  - Trip-3 build judge finding 1 (`handlers.go:172,183`,
    `view.go:63,77-78,263,302-303`): the drawer's `sig` covers only what
    `drawer-head` and `drawer-list` render, so the clock alone never
    changes it.
    - `s.view(j)` takes no clock and fills no age. `ticket` no longer
      takes `now`.
    - A board-only step fills `Ago` on every card, and `Waited` and
      `WaitedAt` on every ticket, from `s.deps.Now()`. `buildBoard` calls
      it for each job it shows. The board's `sig` still covers the ages.
    - The drawer builds its `Job` with `s.view(j)` alone.
    - `TestPollSig` gets a case: the fixture's `deps.Now` is a clock the
      test moves (`testkit.FakeClock`, moved with `Sleep`), and the job's
      `UpdatedAt` is a few seconds before it. Take the drawer's `sig` from
      a full render, move the clock 30 s, and poll with that `sig`: 204,
      empty body. In the same case, the board's poll with the `sig` taken
      before the move gets 200, since the card's age changed.
  - Finding 2 (`templates/page.html:7`, `templates/board.html:3`): one
    `title` template writes
    `{{if .Needs}}({{.NeedsCount}}) {{end}}Software Factory – {{.Project}}`.
    `page` uses it in `<head>`, and the board's OOB answer uses it in
    place of its own `<title>` line. Add `TestPageTitleCount`: `GET /`
    with the fixture's one waiting job holds
    `<title>(1) Software Factory – `; after the job is saved in `build`,
    `GET /` holds `<title>Software Factory – ` with no count.
  - Finding 3 (`static/app.js`): port `revealPick(side)` from the
    reference (`dashboard.html:1403-1410`). In `htmx:afterSettle`, after a
    swap into `#drawer` and after `setDrawer(true)`, when `#drawer-list`
    is the side `nav`, scroll it on both axes so its
    `[aria-current="true"]` pick is inside its box, with the reference's
    8 px margin. A poll swaps into `#drawer-list`, never `#drawer`, so it
    never calls it, and the reader's scroll stays (criterion 16).
  - Check in a browser against a demo built from HEAD (`mise run demo`, or
    `go run ./internal/testkit/demo -dir <folder> -port <free port>` when
    8000 is taken; never a server that was already running):
    - set the open job's `updatedAt` in its `job.json` to now, and see its
      drawer polls answer 204 while its card's age ticks;
    - the title has the count right after load;
    - at 390 px, "Read why" on the escalation ticket shows the picked
      judge file in the Trips strip;
    - a changing poll still leaves the strip where it was scrolled.
  - `go test -race ./internal/dashboard/`, `mise run check` and
    `go test -race -count=1 ./...` in the module folder must pass. Retake
    the proof of criteria 14 and 22, replacing the stale files.
- Done when: acceptance criteria 14, 22, and the Go tests of criteria 15
  and 16 (`TestBoardChips`, `TestPageTitleCount`, `TestPollSig`,
  `TestControlIDs`) and criterion 15's `grep` pass. T18 takes their
  browser proof.

### T18: Retake the proof of criteria 15 and 16
- Specialist: general
- Files: none in the repo. Proof only.
- Pattern: none
- Does:
  - Trip-3 build judge findings 1 to 3 change criteria 15 and 16, and
    `ac16-network-204.txt` was taken on an idle job. After T17, take every
    item on the `Proof:` lines of criteria 15 and 16 from a demo built
    from HEAD. Run `mise run demo` in the module folder, or
    `go run ./internal/testkit/demo -dir <folder> -port <free port>` when
    8000 is taken. Never use the factory's Target or any other server
    that was already running. Before you start, check that the page is
    current: right after load, `document.title` starts with the demo's
    needs-you count in parentheses, for example `(5) `.
  - Replace every old `ac15-*` and `ac16-*` file in the proof folder.
    Leave the `ac17-*` files alone.
  - No screenshot may show a toast that its criterion doesn't expect.
  - How to set up the harder items:
    - a write in the last minute: with the drawer open on a job, set
      `updatedAt` in `<folder>/.factory/jobs/<id>/job.json` to the current
      UTC time (for example with `jq`), leaving the rest as it is. Then
      record the network list for 30 s: the `/jobs/…&sig=…` polls answer
      204. Put the time of the write and that request list in
      `ac16-network-204.txt`, next to the list for no job moving and the
      list after the drawer closes;
    - write a doc or a log while the drawer is open: write the file into
      the same job folder;
    - the 390 px shots: resize the browser to 390 px wide before you open
      the drawer. For the revealed pick, click "Read why" on the
      escalation ticket and take the screenshot without scrolling the
      strip. Then report the strip's `scrollLeft` and the bounding boxes
      of the strip and of its `aria-current="true"` pick;
    - the network list: the browser tool's request list.
  - Change no code. If a check fails, record what you saw in the proof
    file and in your build notes.
- Done when: acceptance criteria 15, 16

### T19: Escape raw HTML, keep the drawer's picks and tab, toast unreachable actions
- Specialist: frontend
- Files: `internal/dashboard/markdown.go`,
  `internal/dashboard/server_test.go`, `internal/dashboard/static/app.js`,
  `internal/dashboard/templates/job.html`, `README.md` (module folder)
- Pattern: Markdown: goldmark with the GFM extension and the `links` AST
  transformer in `internal/dashboard/markdown.go`, with `html.WithUnsafe`
  never set; safe links: the reference's `safeUrl` and `safeHref`
  (`git show f7fb2cf:stow/factory/.local/share/factory/dashboard.html`,
  `:527-540`); UI: `internal/dashboard/templates/*.html` with htmx 2, plus
  `internal/dashboard/static/app.js`; toasts: `toast()` in `app.js`, as the
  refused action's toast in `htmx:beforeSwap`; tests:
  `internal/dashboard/server_test.go`. Drawer parity is checked against
  `dashboard.html:1285,1294-1320` (`drawer.pick`, `drawer.tab`).
- Does:
  - Trip-4 validation judge finding 1 (`markdown.go:79-88`,
    `server_test.go:174-188`):
    - add `safeHref(dest string) bool`, ported from the reference. False
      for any control character (U+0000 to U+001F, U+007F), and for a
      destination that starts with two of `/` and `\` (`//host`, `/\host`,
      `\host`). With a scheme, true only for `http://` or `https://`
      followed by a character other than `/`, with no space. Otherwise
      (relative, `/path`, `#frag`) true;
    - in the `links` transformer, check each destination before `rewrite`.
      A `*ast.Link` that fails is replaced by its children, in place, with
      no `<a>`. A `*ast.AutoLink` that fails (`<javascript:…>`, and an
      email autolink, which renders as `mailto:`) is replaced by
      `ast.NewString` of its label, which the renderer escapes. Collect the
      nodes during the walk and replace them after it;
    - add a `renderer.NodeRenderer` for `ast.KindRawHTML` and
      `ast.KindHTMLBlock`, registered with
      `goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(…, 100)))`.
      goldmark registers renderers from the highest priority value down,
      so a value below the HTML renderer's 1000 wins. Inline raw HTML
      writes each segment through `util.EscapeHTML`. An HTML block writes
      `<p>`, its lines and its closure line escaped, then `</p>`;
    - fix the comment on `render` and the `#nosec G203` note: raw HTML is
      escaped, and unsafe links render as text;
    - `TestMarkdownIsSafe`: keep the fixture's lines, and add
      `[far](//evil.example/x)`, `<javascript:alert(2)>` and
      `a <b onclick=alert(1)>tag</b> mid-line`. Assert criterion 14's
      rules. The body holds `&lt;script&gt;alert(1)&lt;/script&gt;`,
      `&lt;img src=x onerror=alert(1)&gt;` and `&lt;b onclick=alert(1)&gt;`.
      It holds none of `<script`, `<img src=x`, `<b onclick`,
      `raw HTML omitted`, `href=""`, `href="javascript` and `href="//`.
      `bad` and `far` are there, and no `<a` holds them (a regexp such as
      `<a [^>]*>bad</a>` doesn't match). The `https://example.com` link
      and the rewritten relative image and link stay. Don't fail on the
      bare words `onerror` or `javascript:`, since escaped text holds them.
  - Finding 2 (`templates/drawer.html:37`, `handlers.go:168-172`,
    `static/app.js:105-108`, `templates/job.html:4,46`):
    - `app.js` keeps the drawer's state as the reference does: the job on
      show, the last tab, and one pick per tab. The last tab starts as
      Timeline. After each swap into `#drawer`, it reads the job from
      `#drawer-root[data-drawer]`, the tab from the selected
      `[role="tab"]` and the pick from `#drawer-list [aria-current="true"]`.
      A different job empties the picks first. A click on an enabled
      `.pick` stores it for the current tab. Closing the drawer forgets the
      job and the picks, and keeps the last tab;
    - in `htmx:configRequest`, a request from a `[role="tab"]` button adds
      `pick` with that tab's stored pick, when there is one. ←/→ click the
      tab, so they go the same way. The poll keeps sending the current
      pick;
    - cards and tickets get `data-open="/jobs/<id>"`, with no tab.
      `openJob(url)` adds `tab=<last tab>` when the URL names none. Toast
      and notification clicks call it the same way. "Read why" and "Open
      logs" keep naming their tab;
    - change nothing on the server: `drawer` already honours `pick`, and a
      missing `tab` means Timeline.
  - Finding 3 (`static/app.js:111-117`): on `htmx:sendError` for a POST,
    show a `Not done` toast of kind `error` that reads
    `<action> <id>: can't reach the dashboard`. Take `<id>` and `<action>`
    from the request path, `/jobs/<id>/<action>`. htmx 2.0.11 fires
    `htmx:sendError` when a request gets no response.
  - Package `README.md`, the "Dashboard" convention (`README.md:231-232`):
    Markdown goes through goldmark, raw HTML shows as escaped text, and a
    link whose destination isn't http(s), relative or `#` shows as its
    label.
  - Check in a browser against a demo built from HEAD: `mise run demo` in
    the module folder, or
    `go run ./internal/testkit/demo -dir <folder> -port <free port>` when
    8000 is taken. Never use the factory's Target or any other server that
    was already running. Take the proof of criteria 29, 30 and 31 there:
    - criterion 31 needs the server stopped with the page open: stop the
      demo process you started, then click;
    - the request list and `outerHTML` come from the browser tool;
    - no screenshot may show a toast that its criterion doesn't expect.
  - While there, check that the change to `app.js` broke nothing that
    criteria 15 and 16 prove: ←/→ leave focus on the active tab, Esc
    returns focus to the opener, and at 390 px "Read why" on the
    escalation ticket still shows its pick in the Trips strip. Write what
    you saw in your build notes. Their proof isn't retaken.
  - `go test -race ./internal/dashboard/`, `mise run check` and
    `go test -race -count=1 ./...` in the module folder must pass. Retake
    the proof of criteria 14 and 22, replacing the stale files.
  - Commit only the files you changed, by name. The untracked
    `.playwright-mcp/` folder at the worktree root comes from the browser
    tool: never commit it.
- Done when: acceptance criteria 14, 22, 29, 30, 31

### T20: Judge links as goldmark writes them, open every link in a new tab, complete criterion 30's proof
- Specialist: frontend
- Files: `internal/dashboard/markdown.go`,
  `internal/dashboard/server_test.go`, `README.md` (module folder)
- Pattern: Markdown: goldmark with the GFM extension and the `links` AST
  transformer in `internal/dashboard/markdown.go`, with `html.WithUnsafe`
  never set; safe links and link targets: the reference's `safeHref` and
  `inline()`
  (`git show f7fb2cf:stow/factory/.local/share/factory/dashboard.html`,
  `:535-539,561-566`); goldmark's own resolution: `util.URLEscape(…, true)`
  in goldmark v1.8.7 (`util/util.go:688-693`), which `renderLink` calls
  (`renderer/html/html.go:590`); tests:
  `internal/dashboard/server_test.go`
- Does:
  - Trip-5 build judge finding 1 (`markdown.go:45,49`): `safeHref` checks
    the raw destination, and goldmark resolves backslash escapes and
    entity references only when it writes the href.
    - In the `links` transformer, resolve a `*ast.Link`'s or
      `*ast.Image`'s destination once, with the three steps
      `util.URLEscape(…, true)` runs: `util.UnescapePunctuations`, then
      `util.ResolveNumericReferences`, then `util.ResolveEntityNames`. A
      link to a reference definition holds the definition's raw
      destination, so it goes the same way.
    - Pass a link's resolved form to `safeHref`. A link that fails is
      unlinked as now.
    - `rewrite` takes the resolved form and reports whether it built a
      file URL. Only then does the node's `Destination` change, to that
      URL. A destination that `rewrite` leaves alone (a scheme, `#`, `/`,
      `\`) keeps its raw bytes, so goldmark resolves it exactly once, as
      now. Never store the resolved form itself: goldmark would resolve it
      again (`/&amp;#x2F;x` → `/&#x2F;x` → `//x`).
    - `*ast.AutoLink` needs no change for this finding: `renderAutoLink`
      writes `n.URL(source)` with no resolution
      (`util.URLEscape(…, false)`, `html.go:513`), so `safeHref` already
      sees what is written.
  - Finding 2 (`markdown.go:50-57`, `server_test.go:196`): every link the
    transformer keeps gets `target="_blank"` and
    `rel="noopener noreferrer"`, as the reference's `inline()` gave every
    link (`dashboard.html:562,566`):
    - a `*ast.Link`, whatever its destination: http(s), a rewritten
      relative file link, `/path` or `#frag`;
    - a kept `*ast.AutoLink`: a bare URL that GFM links, `<https://…>`,
      `www.…`. goldmark writes an autolink's attributes
      (`html.go:521-524`).
  - `TestMarkdownIsSafe`: keep the fixture's lines and assertions, except
    the two `target` assertions changed below, and add:
    - `[enc](/&#x2F;evil.example/x)`, `[dec](/&#47;evil.example/x)`,
      `[named](/&sol;evil.example/x)`, and `[refd][r]` with the definition
      `[r]: /&#x2F;evil.example/x` on its own line. `enc`, `dec`, `named`
      and `refd` are in the body, and no `<a>` holds any of them (the
      existing label regexp). `href="//` stays in the forbidden list;
    - `see https://github.com/o/r/pull/1 here` and
      `<https://example.com/x>`. The body holds
      `<a href="https://github.com/o/r/pull/1" target="_blank" rel="noopener noreferrer">`
      and
      `<a href="https://example.com/x" target="_blank" rel="noopener noreferrer">`;
    - the `https://example.com` link's assertion becomes
      `href="https://example.com" target="_blank" rel="noopener noreferrer"`,
      and the relative link's becomes
      `<a href="/jobs/<id>/file?path=x.md" target="_blank" rel="noopener noreferrer">rel</a>`.
  - Comments: the `links` comment says every kept link opens in a new tab
    and an unsafe one renders as its label; `safeHref`'s says it judges
    the resolved destination, and writes `\\host` as the code checks it;
    `render`'s reads as one paragraph (it breaks after "rel is the" now,
    `markdown.go:140-143`).
  - Package `README.md`, the "Dashboard" convention (`README.md:232-233`):
    a link's destination is judged after goldmark resolves its escapes and
    entities, and every link opens in a new tab.
  - Finding 3, criterion 30's proof. `app.js` doesn't change, so leave
    `ac30-trips-after-arrows.png`, `ac30-tab-request.txt` and
    `ac30-grep.txt` alone. In one pass on `rate-limit`, take
    `ac30-docs-before-roundtrip.png` (Docs with `design` picked, before
    Timeline) and retake `ac30-docs-after-roundtrip.png`. Replace
    `ac30-second-job-trips.png` with `order-history`'s drawer opened on
    Trips, the last tab used, showing its default pick.
  - Check in a browser against a demo built from HEAD: `mise run demo` in
    the module folder, or
    `go run ./internal/testkit/demo -dir <folder> -port <free port>` when
    8000 is taken. Never use the factory's Target or any other server that
    was already running. Retake the proof of criterion 29 in full,
    replacing every `ac29-*` file:
    - the doc screenshot and the Risks bullet's `outerHTML`;
    - the bare URL's `<a>` `outerHTML` on `search-filters`'
      `validation-e2e.env1.md`;
    - after a click on "the issue", and again after a click on the bare
      URL: the browser tool's tab list, which shows a new tab, and a
      screenshot of the dashboard's tab with the drawer still open. The
      new tab may fail to load (the demo hosts are fake, and the sandbox
      may block the network); that it opened is what counts;
    - no screenshot may show a toast that its criterion doesn't expect.
  - `go test -race -count=1 ./internal/dashboard/`, `mise run check` and
    `go test -race -count=1 ./...` in the module folder must pass. Retake
    `ac14-tests.txt`, `ac14-curl.txt`, `ac22-check.txt` and
    `ac22-tests.txt` from the new HEAD, replacing the stale files.
  - Commit only the files you changed, by name. The untracked
    `.playwright-mcp/` folder at the worktree root comes from the browser
    tool: never commit it.
- Done when: acceptance criteria 14, 22, 29, 30

### T21: Link email addresses as `mailto:`
- Specialist: frontend
- Files: `internal/dashboard/markdown.go`,
  `internal/dashboard/server_test.go`, `internal/testkit/demo/seed.go`,
  `README.md` (module folder)
- Pattern: Markdown: goldmark with the GFM extension and the `links` AST
  transformer in `internal/dashboard/markdown.go`, with `html.WithUnsafe`
  never set; safe links: `safeHref` in the same file, which judges a
  destination as goldmark writes it (T20); goldmark's email autolink:
  `renderAutoLink` writes `mailto:` before an `ast.AutoLinkEmail`'s URL
  (goldmark v1.8.7 `renderer/html/html.go:513-517`); tests:
  `internal/dashboard/server_test.go`; demo data:
  `internal/testkit/demo/seed.go`
- Does:
  - `feedback-1.md`, "mailto link on top of the text", the human's answer
    to the trip-6 build judge's question 1 (`markdown.go:58`): an email
    address is a `mailto:` link over its text.
    - `safeHref`: with a scheme, also return true for `mailto:`, in any
      case, followed by at least one character and with no space. The
      control-character and `//host` checks stay first, and every other
      scheme stays refused. Its comment names `mailto:`.
    - In the `links` transformer's `*ast.AutoLink` case, drop
      `|| n.AutoLinkType == ast.AutoLinkEmail`. Pass `safeHref` the href
      goldmark writes: for an `ast.AutoLinkEmail` whose URL doesn't start
      with `mailto:` (any case), `mailto:` plus the URL, as
      `renderAutoLink` does. A kept email autolink gets `target` and `rel`
      through the existing two lines, like every kept link.
    - `*ast.Link` needs no change: `[text](mailto:…)` goes through
      `safeHref`, and `rewrite` already leaves a destination with a scheme
      alone.
  - `TestMarkdownIsSafe`: keep the fixture's lines and assertions, and add
    the line
    `write a@b.co or <c@d.co> or [mail](mailto:e@f.co), not [nomail](mailto:)`.
    Assert the three `mailto:` anchors of criterion 14, exactly as written
    there. Add `nomail` to the labels the body must hold and to the labels
    no `<a>` may hold.
  - Demo seed, `dark-mode`'s tech discovery (`seed.go:414`): add a second
    Risks bullet after the "Old prototype" one:
    `- Token names need sign-off from design@acme.dev or <brand@acme.dev>.`
    Nothing else in the seed changes.
  - Package `README.md`, the "Dashboard" convention (`README.md:231-235`):
    a link whose destination isn't http(s), `mailto:`, relative or `#`
    shows as its label, and an email address is a `mailto:` link.
  - Check in a browser against a demo built from HEAD: `mise run demo` in
    the module folder, or
    `go run ./internal/testkit/demo -dir <folder> -port <free port>` when
    8000 is taken. Never use the factory's Target or any other server that
    was already running. Take the proof of criterion 32 there:
    - a click on a `mailto:` link may open an empty tab, or nothing, in the
      browser tool; what counts is that the dashboard's tab stays put;
    - in the same pass, retake `ac29-escaped-html-drawer.png`, since the
      doc it shows gains a bullet. Leave the other `ac29-*` files alone;
    - no screenshot may show a toast that its criterion doesn't expect.
  - `go test -race -count=1 ./internal/dashboard/`, `mise run check` and
    `go test -race -count=1 ./...` in the module folder must pass. Retake
    `ac14-tests.txt`, `ac14-curl.txt`, `ac22-check.txt` and
    `ac22-tests.txt` from the new HEAD, replacing the stale files.
  - Commit only the files you changed, by name. The untracked
    `.playwright-mcp/` folder at the worktree root comes from the browser
    tool: never commit it.
- Done when: acceptance criteria 14, 22, 32

### T22: Fix and test `internal/git`
- Specialist: backend
- Files: `internal/git/git.go`, `internal/git/git_test.go` (new)
- Pattern: external commands: `proc.Runner.Run` with `proc.Check`
  (`internal/proc/runner.go`), as `DeleteBranch` in `internal/git/git.go`
  uses them; failure reasons: `proc.ExitError`
  (`internal/proc/exiterror.go`); a git path from
  `git rev-parse --git-path`, joined to the dir when relative:
  `EnsureExcluded` in `internal/git/git.go`; tests: stdlib `testing`,
  table tests, no testify, a `TestMain` that calls `testkit.ClearGitEnv()`
  first (`internal/proc/proc_test.go:15-18`), repos from
  `testkit.TempRepo` and commands through `testkit.Git`
  (`internal/testkit/repo.go`, `internal/testkit/testkit_test.go`)
- Does:
  - `feedback-2.md` item 3, `remoteGone` is too loose (`git.go:20`): it
    matches `remote ref does not exist` only. `branchNotFound` stays.
  - Item 4, `Rebase` treats every non-zero exit as a conflict
    (`git.go:121-139`). After a non-zero `git rebase origin/<base>`:
    - a rebase is in progress when `rebase-merge` or `rebase-apply`, as
      `git rev-parse --git-path <name>` names it in `cwd`, exists. Join a
      relative answer to `cwd`, as `EnsureExcluded` does with its path;
      pull that lookup into one small helper both use;
    - in progress: read the unmerged paths
      (`git diff --name-only --diff-filter=U`), then run
      `git rebase --abort` and return its error if it fails. Return
      conflict true when there were unmerged paths. With none, return the
      rebase's `proc.Check` error;
    - not in progress: return the rebase's `proc.Check` error, with nothing
      to abort;
    - never match git's words, such as `CONFLICT`: git translates them;
    - the doc comment says that a stop with unmerged paths is a conflict,
      aborted, with conflict true, and that any other failure is an error,
      with which the driver stops the job (`internal/driver/run.go:126-129`).
  - Item 5, `factoryOnly` skips the check for `factory-proof/*`: add the
    comment of criterion 36 by that check. The code stays as it is.
  - Item 2, `internal/git/git.go` has no tests: add
    `internal/git/git_test.go`, package `git`, with a `TestMain` that calls
    `testkit.ClearGitEnv()` first. `TestCreateWorktree`, `TestPush`,
    `TestDeleteBranch` and `TestRebase` hold the cases of criteria 33, 34
    and 35:
    - each case on its own `testkit.TempRepo`, a worktree path under
      `t.TempDir()` put through `filepath.EvalSymlinks` as `TempRepo` does,
      `Git{Exec: proc.RealRunner{}, Repo: r.Repo}` and `t.Context()`;
    - set `rebase.autoStash` to `false` in the temp repo, so a global git
      config can't change the dirty-tree case;
    - before `DeleteBranch` on a branch made by `CreateWorktree`, remove
      its worktree with `RemoveWorktree`, as `Discard` does: git can't
      delete a branch a worktree has checked out;
    - check the outcome with `testkit.Git` on the repo, the worktree and
      the origin, and failures with `errors.As` for `*proc.ExitError`;
    - the `factory-proof/<id>` case pushes an orphan commit to
      `refs/heads/factory-proof/<id>` on origin with `testkit.Git`, as
      `pushProof` does, with no local branch;
    - the `Repository not found` case wraps `proc.RealRunner` in a test
      runner that answers `git push origin --delete <branch>` with exit 128
      and `remote: Repository not found.` plus
      `fatal: repository 'https://github.com/o/r.git/' not found` on stderr
      and in `Combined`, and passes every other command through.
  - In the module folder, `go test -race -count=1 -v ./internal/git/`,
    `mise run check` and `go test -race -count=1 ./...` pass. Save the
    proof of criteria 33 to 36, and retake `ac22-check.txt` and
    `ac22-tests.txt` from the new HEAD, replacing the old files.
  - Commit only these two files, by name. The untracked `.playwright-mcp/`
    folder at the worktree root comes from the browser tool: never commit
    it.
- Done when: acceptance criteria 22, 33, 34, 35, 36

### T23: Drop this job's docs from the branch
- Specialist: general
- Files: `docs/requirements/rewrite-factory-golang.md`,
  `docs/tech-discovery/rewrite-factory-golang.md`,
  `docs/design-docs/rewrite-factory-golang.md`,
  `docs/specs/rewrite-factory-golang.md`,
  `docs/test-plans/rewrite-factory-golang.md` (repo root; the index only)
- Pattern: none
- Does:
  - `feedback-2.md` item 1, the job's docs are on the branch: at the
    worktree root, first check that
    `git ls-tree -r --name-only HEAD -- docs/` lists only this job's
    `rewrite-factory-golang.md` docs. If it lists any other file, remove
    nothing and say so in your build notes.
  - Run `git rm -r --cached -- docs/` and commit it alone as
    `fix: drop this job's docs from the branch`. `--cached` keeps the files
    in the worktree, where the TS factory driving this job and every later
    role read them. Never delete or edit the worktree copies.
  - Add `docs/` to no `.gitignore` and no `info/exclude`: the TS factory
    `git add`s the test plan after the build, and git refuses to add an
    ignored path, which would stop the job.
  - Take criterion 37's proof right after the commit.
  - Never run `git add -A` or `git add .`: the docs and `.playwright-mcp/`
    are untracked now.
- Done when: acceptance criteria 37

### T24: Give each agent run a scratch folder, and let Playwright save files outside the worktree
- Specialist: backend
- Files: `internal/proc/script.go`, `internal/proc/proc_test.go`,
  `internal/harness/playwright.go`, `internal/harness/command_test.go`
- Pattern: run scripts: `proc.WriteRunScript` with `proc.Shq`
  (`internal/proc/script.go`); the browser roles' MCP server: the one value
  `harness.Playwright` (`internal/harness/playwright.go`); tests: stdlib
  `testing`, no testify, files under `t.TempDir()`, real bash through
  `InlineSpawner{Exec: proc.RealRunner{}}`, as
  `internal/proc/spawn_test.go` runs real scripts; `proc_test.go`'s
  `TestMain` stays as it is
- Does:
  - `feedback-3.md` item 2, PR #5's run script (`writeRunScript` in
    `git show 8f48079:stow/factory/.local/share/factory/src/spawn.ts`). In
    `WriteRunScript`:
    - `tmp := Shq(req.ScriptFile + ".tmp")`;
    - after the `cd` line, add
      `"mkdir -p " + tmp + " && export TMPDIR=" + tmp + " PLAYWRIGHT_MCP_OUTPUT_DIR=" + tmp + "/playwright"`;
    - replace the done-file line with three lines:
      `status="${PIPESTATUS[0]}"`, `"rm -rf " + tmp`, and
      `` `echo "$status" > ` + Shq(req.DoneFile) ``;
    - a comment says why, as PR #5's does: each run gets its own scratch
      folder, deleted here, because agents can't run `rm -rf` (the
      managed policy denies it). The doc comment of `WriteRunScript` names
      the folder;
    - the `cd` line stays first, so a bad cwd still writes 97 and makes no
      folder.
  - Update `TestWriteRunScript` to the new script, and add
    `TestRunScriptScratch` (criterion 39). Its `Command` is plain bash, for
    example
    `printf '%s\n' "$TMPDIR" "$PLAYWRIGHT_MCP_OUTPUT_DIR" > <out>; touch "$TMPDIR/x"; exit 3`,
    with `<out>`, the script, the log and the done file under
    `t.TempDir()`, and no `Tail`.
  - Item 4: append `"--allow-unrestricted-file-access"` to
    `harness.Playwright.Args`, after `--headless`. Extend its comment: the
    flag lets browser roles save screenshots into the job's proof folder,
    outside the worktree. Add the flag to both `checkFile` calls in
    `command_test.go` (`:86`, `:118`).
  - In the module folder, run
    `go test -race -count=1 -v -run TestCommand ./internal/harness/`,
    criterion 39's command, `mise run check` and
    `go test -race -count=1 ./...`. Save the proof of criterion 5 (replace
    `ac5-command.txt`) and of criterion 39.
  - Commit only these four files, by name, as
    `enh: give each agent run a scratch folder and let playwright save proof files`.
    Never run `git add -A` or `git add .`: the untracked `.playwright-mcp/`
    must never be committed.
- Done when: acceptance criteria 5, 39

### T25: Bring the roles to PR #5, document it, and drop the docs again
- Specialist: general
- Files: `roles/_common.md`, `roles/access-checker.md`,
  `roles/build-judge.md`, `roles/discovery-reviewer.md`,
  `roles/reporter.md`, `roles/reviewer-code.md`,
  `roles/reviewer-product.md`, `roles/reviewer-security.md`,
  `roles/reviewer-ui.md`, `roles/reviewer-ux.md`, `roles/summarizer.md`,
  `roles/validation-judge.md`, `roles/validator-capacity.md`,
  `roles/validator-e2e.md`, `roles/validator-load.md`,
  `roles/validator-user.md`, `README.md` (module folder); `docs/` at the
  repo root (the index only)
- Pattern: none (role text comes word for word from `8f48079`; the package
  README keeps its sections)
- Does:
  - `feedback-3.md` item 1: in each of the 15 roles above, line 4
    `tools: [read, grep, glob, bash, write]` becomes
    `tools: [read, grep, glob, bash, edit, write]`, as in `8f48079`. The
    other 12 roles already have it; leave them.
  - Item 3: in the `## Never` list of `roles/_common.md`, make the
    `- Never write a file other` bullet and the two after it read word for
    word as in
    `git show 8f48079:stow/factory/.local/share/factory/roles/_common.md`:

    ```
    - Never write a file other than your Output, unless your role says so
      (builders commit code and save proof). No notes, scratch files or copies in
      the repo; put scratch work in `$TMPDIR`. Each run gets its own, and the
      factory deletes it afterwards, so don't clean it up. `rm -rf` is blocked.
    - Change files with the edit tool, not with python, perl or sed scripts.
    - Stop any server or background process you started, with `kill <pid>`.
    ```

    Keep the branch's `Docs` line (`_common.md:18`). Afterwards
    `git diff 8f48079 HEAD -- roles/` in the module folder shows only that
    line's hunk.
  - Items 2 and 4 in the package `README.md`:
    - `## State`: one sentence that each agent run gets its own scratch
      folder, `run/<role>-<n>.sh.tmp`, as its `TMPDIR` (with
      `PLAYWRIGHT_MCP_OUTPUT_DIR` in it), which the run script deletes when
      the agent exits, because agents can't run `rm -rf`;
    - `### Browser roles`: the `npx` line gains
      `--allow-unrestricted-file-access`, with a clause that it lets browser
      roles save screenshots into the job's proof folder.
  - Commit these files by name as
    `enh: give every role the edit tool and the tmpdir rules`.
  - Then drop this job's docs from the index again, as T23 did. First check
    that `git ls-tree -r --name-only HEAD -- docs/` lists only this job's
    `rewrite-factory-golang.md` docs; if it lists any other file, remove
    nothing and say so in your build notes. Run
    `git rm -r --cached -- docs/` and commit it alone as
    `fix: drop this job's docs from the branch`. Never delete or edit the
    worktree copies, and add `docs/` to no `.gitignore` and no
    `info/exclude`.
  - In the module folder, run `mise run check` and
    `go test -race -count=1 ./...`: the roles are embedded in the binary.
    Save the proof of criteria 23 (replace `ac23-docs.txt`), 37 (replace
    `ac37-docs-off-branch.txt`, right after the docs commit) and 38, and
    retake `ac22-check.txt` and `ac22-tests.txt` from the final HEAD.
  - Never run `git add -A` or `git add .`: the docs and `.playwright-mcp/`
    stay untracked.
- Done when: acceptance criteria 22, 23, 37, 38

## Review
Lenses: product, code, security, ux, ui
The dashboard is rebuilt with a new stack and look, so a user sees the
board, tickets, drawer, toasts and shortcuts change. The CLI gains
`--harness`, and status output changes for multi-line reasons. This trip
stops the drawer re-rendering when nothing in it changed, shows the
needs-you count in the tab title from the first load, and scrolls the
picked file into view when the drawer opens or a tab switches. Trip 5
shows a doc's raw HTML as text and unsafe links as plain text, keeps each
drawer tab's pick and the last tab used, and toasts an action that can't
reach the server. Trip 6 opens every link in a rendered doc in a new tab,
bare URLs and relative file links included, and keeps an encoded `//host`
link as plain text.
Cycle 2 makes an email address in a rendered doc a `mailto:` link over its
text. Cycle 3 changes nothing a user sees in the app: it fixes and tests
`internal/git` and drops this job's docs from the branch. ux and ui stay
because the branch as a whole rebuilds the dashboard.
Cycle 4 changes nothing a user sees in the app either: it ports PR #5's
run script, Playwright flag and role rules, and drops this job's docs from
the branch again.

## Changes
- Build judge finding 1, "Read why" and "Open logs" break the drawer (`trip-1/build-judge.md`): T12
- Finding 2, the drawer refreshes only on Timeline: T12
- Finding 3, verdict chips missing on cards and tickets: T12, using T11's exported lists
- Finding 4, Discard confirm text false without a PR: T12
- Finding 5, drawer focus and ←/→ keys: T12
- Finding 6, Markdown heading sizes: T12
- Finding 7, help modifier key: T12
- Finding 8, `GrillTurn` hides the real cause: T11
- Finding 9, `driver.log` lacks the full reason: T11
- Finding 10, a second color rule in `cli`: T11; README convention in T13
- Finding 11, duplicated domain lists: T11
- Finding 12, untidy `go.mod`: T11; the `mise run check` guard in T13
- Finding 13, README names `app.Deps`: T13
- Finding 14, dead `Git.CommitPaths`: T11
- Stale proof of criteria 2, 15, 16, 17 and 22 (the judge's "Why"): T13 retakes 2 and 22, T12 retakes 15, 16 and 17
- Trip-2 build judge finding 1, false toasts and notifications while a drawer is open (`trip-2/build-judge.md`): T15
- Trip-2 finding 2, both polls swap unchanged regions, drop focus and scroll, and build a pane they discard: T15
- Trip-2 finding 3, `TestUseColor` and `TestGrillTurnErrors` are weaker than criteria 27 and 25: T14
- Trip-2 finding 4, a hand-made `.chip` pill next to daisyUI's `badge`: T15
- Trip-2 finding 5, missing and stale proof for criteria 15, 16 and 17: T16, after T15
- Trip-2 note that an APPROVE will escalate (new dependencies, hooks, build config, blueprint, the pi browser assumption): no task, since it is for the human
- Trip-3 build judge finding 1, the drawer's `sig` ticks with the clock (`trip-3/build-judge.md`): T17; criterion 16 tightened, its proof retaken by T18
- Trip-3 finding 2, the tab title lacks the needs-you count until the board changes: T17; criterion 15 gains the title, proof by T18
- Trip-3 finding 3, the picked item isn't revealed when the drawer opens or a tab switches: T17; criterion 15 gains the check, and Out of scope no longer dismisses the Trips strip at 390 px; proof by T18
- Trip-3 stale `ac16-network-204.txt`, taken on an idle job: T18
- Trip-3 note that an APPROVE will still escalate (new dependencies, hooks, build config, blueprint, the pi browser assumption): no task, since it is for the human
- Trip-4 validation judge finding 1, rendered Markdown deletes raw HTML and keeps a `javascript:` link live (`trip-4/validation-judge.md`): T19; criterion 14 changes, criterion 29 is new, and Context records the design correction
- Trip-4 validation finding 2, the drawer forgets a tab's pick and always opens on Timeline: T19; criterion 30 is new
- Trip-4 validation finding 3, an action that can't reach the server fails silently: T19; criterion 31 is new
- Trip-4 validation note that the trip-4 build judge's questions aren't escalated again: no task
- Trip-5 build judge finding 1, an entity- or escape-encoded `//host` gets past `safeHref` (`trip-5/build-judge.md`): T20; criterion 14 names the encoded forms
- Trip-5 finding 2, bare URLs, autolinks and relative file links open in the dashboard's own tab: T20; criteria 14 and 29 say every kept link opens in a new tab
- Trip-5 finding 3, criterion 30's proof lacks the "before" shot and a second job with trips: T20; criterion 30 names `order-history`
- Trip-5 stale proof of criteria 14, 22 and 29 (finding 3): T20
- Trip-5 note that a later APPROVE escalates T19's two `[behaviour]` assumptions: no task, since it is for the human
- Trip-6 build judge findings (`trip-6/build-judge.md`): none, so no task
- `feedback-1.md`, "mailto link on top of the text", the human's answer to the trip-6 build judge's question 1: T21; criterion 14 changes and criterion 32 is new; requirement 7, the requirements' Decisions and design §9 are amended
- Trip-6 build judge question 2, a toast on a GET that gets no answer: `feedback-1.md` doesn't answer it; no task, and T19's `[behaviour]` assumption stays
- `feedback-2.md` item 1, this job's docs are on the branch: T23; requirement 19 changes, requirement 20 and criterion 37 are new; the requirements (requirement 19, Decisions) and design (section 11's note, Risk 15, "Decided without asking") are amended
- `feedback-2.md` item 2, `internal/git/git.go` has no tests: T22; requirement 21, criteria 33, 34 and 35
- `feedback-2.md` item 3, `remoteGone` also matches `Repository not found`: T22; criterion 33
- `feedback-2.md` item 4, `Rebase` calls every failure a conflict: T22; criterion 34
- `feedback-2.md` item 5, `factoryOnly`'s `factory-proof/` exemption has no comment: T22; criterion 36
- `feedback-2.md` note, "Verdict: mergeable" and the dashboard guards it checked: no task
- `feedback-3.md` note, carry PR #5 (`enh/factory-role-permissions`, `8f48079`) into the Go rewrite: T24 and T25; requirements 1, 6 and 18 change and 22 is new; the requirements doc (requirements 1, 6, 18, the new 20, Decisions) and the design (sections 4, 6 and 11) are amended
- `feedback-3.md` item 1, every role gets the edit tool: T25; criterion 23 changes, criterion 38 is new
- `feedback-3.md` item 2, a scratch folder per role run, exported as `TMPDIR` and `PLAYWRIGHT_MCP_OUTPUT_DIR`, deleted after the run with the exit code kept: T24 (code and tests), T25 (README); criterion 39 is new
- `feedback-3.md` item 3, `_common.md`'s `$TMPDIR`, `rm -rf`, edit-tool and `kill <pid>` rules: T25; criterion 38
- `feedback-3.md` item 4, Playwright with `--allow-unrestricted-file-access`: T24 (code and tests), T25 (README); criterion 5 changes
- Trip-8 product review findings 1 and 2 (`trip-8/review-product.md`), `a424056` breaks criterion 23, and whether it ships: answered by `feedback-3.md` (it ships, and every role gets `edit`): T25; criterion 23 changes
- The spec, requirements and design the TS factory commits again after this planning run: T25 drops them; criterion 37's proof is retaken

## Run
T24, T25
