# Test plan: Rewrite the factory CLI in Go

> Request: rebuild the factory cli into golang, with best practices and using the latest go version (already installed)
>
> Install lefthook, formating and linting tools, use mise to manage dependencies

## Validators
Validators: e2e, user

- `e2e` runs every criterion a command can check: the Go suites, the
  toolchain, and the docs and role greps. It also runs the one real job with
  real `claude` (criteria 24 and 39), and the dashboard checks that need
  numbers from the browser tool: the network list, `outerHTML`, the tab list,
  computed styles, bounding boxes, stubbed `Notification`, `confirm` and
  `alert`, and a forced `navigator.platform`. Start C1 first. After its grill
  answers, its job runs in the background (about 10 minutes before), so run
  the other cases while it does.
- What changed since the last validation (trip 7, `97189f2`):
  - cycle 3 fixed and tested `internal/git` and dropped this job's docs from
    the branch (criteria 33 to 37);
  - this cycle carries PR #5 into the Go factory (`feedback-3.md`, criteria
    5, 23, 38 and 39). Every role gets `edit`. Each agent run gets its own
    scratch folder. `_common.md` gets PR #5's rules. Playwright runs with
    `--allow-unrestricted-file-access`.

  No validator has run these yet: C46 to C53 are new. Every real agent now
  runs through the new run script, so C1 runs again with real `claude`, and
  C53 checks the scratch folders its agents leave behind.
- `user` plays Marco, the factory's only user, on the demo dashboard. No
  dashboard or demo file has changed since trip 7:
  `git diff --stat 97189f2 HEAD -- …/internal/dashboard …/internal/testkit`
  prints nothing. But the PR rebuilds the dashboard Marco uses, and this is
  the last validation before it reaches him, so `user` reruns its cases as a
  regression pass.
- `load` and `capacity` are not enabled. The dashboard is a local tool with
  one user, so neither applies.

## Cases

Paths: "module folder" means `stow/factory/.local/share/factory` in the
worktree. Commands run there unless a step says "worktree root". Use
`-count=1`, so no `go test` result comes from the cache. C10 to C13 may cut
their evidence from one run of C9's suite, narrowed to the named tests. C46
to C48 may cut theirs from one run of `go test -race -count=1 -v ./internal/git/`.

The dashboard cases use the demo: C17 to C20, C22 to C25, C27 to C29, and
C40 to C45. Each validator serves its own demo, built from HEAD. In the
module folder, run
`D="$(mktemp -d)/demo" && go run ./internal/testkit/demo -dir "$D" -port 0`
in the background. It prints `http://localhost:<port>`, and that URL is the
app for these cases. Don't use `mise run demo`: its port, 8000, is Marco's
own dashboard. Never test a server you didn't start, because a demo left
over from an earlier trip lacks the fixes. To check the page is current:
right after load, `document.title` is `(5) Software Factory – demo`. Job ids
are `<yymmdd>-<slug>`, and the cases name jobs by slug:

- `onboarding-checklist`: grill, no PR
- `rate-limit`: review, PR #42
- `signup-schema`: escalation, PR #45
- `csv-export`: failure, no PR, docs `spec` and `test-plan` missing, logs
  `planner-1` and `planner-2`
- `search-filters`: env, PR #47
- `order-history`: running review, with chips
- `promo-codes`: running validation, with chips
- `dark-mode` and `gift-cards`: running discovery
- `sitemap`: finalize
- `password-reset` and `image-cdn`: done
- `graphql-cart`: discarded

A job's files are in `$D/.factory/jobs/<id>/`. Write a file to a temp name
first, then `mv` it into place. To "touch" a job, set its `updatedAt` with
`jq --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '.updatedAt = $t' job.json > job.json.tmp && mv job.json.tmp job.json`.
Actions change the seed. A case that says "fresh seed" restarts the demo
with a new `-dir`. The drawer opens on the last tab used, so a case that
expects Timeline first reloads the page. While the drawer is open, the first
click on a dimmed card only closes the drawer (the reference's scrim).
Click again to open that job. C43 stops the demo, so run it last, or on its
own demo. Stop the demo when you're done.

The worktree has two untracked folders that are not part of the change:
`docs/` (this job's docs, kept off the branch on purpose) and
`.playwright-mcp/` (the browser tool's). Leave both alone.

### C1: A real job runs end to end with the Go binary and real claude
- Criterion: 24
- Validator: e2e
- Data: a new scratch folder `S=$(mktemp -d)` holding the binary, fakegh, a
  bare `origin.git` and a repo. Real `claude`, which is signed in. The real
  `gh` never runs. Nothing goes to GitHub or into this repo. Remove nothing
  until the report is written: C53 reads this job's files.
- Steps:
  1. In the module folder:
     `S=$(mktemp -d) && FACTORY_BIN_DIR="$S/bin" mise run install && go build -o "$S/bin/gh" ./internal/testkit/fakegh`.
  2. `mkdir -p "$S/gh" && export PATH="$S/bin:$PATH" FAKE_GH_DIR="$S/gh"`.
     Then `command -v gh factory` must print `$S/bin/gh` and
     `$S/bin/factory`. Stop the case if either is something else.
  3. `git init -q --bare -b main "$S/origin.git" && git init -q -b main "$S/repo"`.
     In `$S/repo`, write two files:
     - `AGENTS.md`, saying shell scripts are validated with `bash -n <file>`
       and there is no dev server;
     - `.factory.json`:
       `{"validators":["e2e"],"maxTrips":1,"models":{"claude":{"high":"sonnet"}}}`.

     Then
     `git -C "$S/repo" add -A && git -C "$S/repo" commit -qm init && git -C "$S/repo" remote add origin "$S/origin.git" && git -C "$S/repo" push -q -u origin main`.
  4. `factory new --repo "$S/repo" -- "add a hello.sh script that prints hello"`.
     Note the job id it prints, and the first grill question.
  5. Answer each question as Marco with
     `factory answer <id> --repo "$S/repo" -- "<answer>"`. He wants exactly
     that script, deliverable `pr`, and access to `bash` only. Stop when the
     grill ends and the driver starts in the background.
  6. Run the other e2e cases. Every few minutes, run
     `factory status <id> --repo "$S/repo"`. At human review, run
     `factory approve <id> --repo "$S/repo"`. At a cap or env stop, do what
     the status hint says (`approve` or `run`). Stop at `done`, or 20
     minutes after step 4.
  7. Record the following, each command followed by its output:
     - `factory status <id> --repo "$S/repo"`;
     - `grep -E '"pr","(create","--draft|ready)"' "$S/gh/calls.jsonl"`;
     - `git ls-remote "$S/origin.git"`;
     - `git -C "$S/repo" fetch -q && git -C "$S/repo" ls-tree -r --name-only origin/<job branch>`,
       where the job branch comes from `factory status <id> --json`;
     - `ls "$S/repo/.factory/jobs/<id>/docs"`;
     - `cat "$S/repo/.factory/jobs/<id>/activity.log"`.
- Expected:
  - `factory status` shows `done`.
  - `calls.jsonl` has one `pr create --draft` and one `pr ready`.
  - The origin has the job branch and `refs/heads/factory-proof/<id>`.
  - The branch's tree has no path under `docs/`.
  - The docs folder lists `design.md`, `requirements.md`, `spec.md`,
    `tech-discovery.md` and `test-plan.md`.
  - In the activity log, `opened draft PR` comes after the first builder's
    line.

### C2: The branch contains main at f7fb2cf
- Criterion: 1
- Validator: e2e
- Data: none
- Steps:
  1. At the worktree root:
     `git fetch -q origin && git merge-base --is-ancestor f7fb2cf HEAD && echo contains; git log --oneline -3 HEAD`.
- Expected: prints `contains`, then the last three commits.

### C3: The Go module is 1.27.4, tidy, with only cobra and goldmark
- Criterion: 2
- Validator: e2e
- Data: none
- Steps:
  1. `go list -m -f '{{.GoVersion}}' && go list -m -f '{{if not .Indirect}}{{.Path}}{{end}}' all | grep . && go mod tidy -diff && go build ./... && echo built`.
- Expected: the output is these lines and nothing else, then exit 0:
  - `1.27.4`
  - `github.com/marco-souza/nixos/stow/factory`
  - `github.com/spf13/cobra`
  - `github.com/yuin/goldmark`
  - `built`

### C4: Config is deep-merged, then strictly decoded
- Criterion: 3
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestLoad ./internal/config/`.
- Expected: `ok`. The subtests cover each case of criterion 3:
  - no file;
  - a partial `models`;
  - a partial `timeoutsMin` and `hooks`;
  - `validators` replaced;
  - `"base": null`;
  - `docs`, `docsCommitType` and `roles.<name>.harness` failing with the
    file path in the message;
  - an unknown validator, a bad `defaultHarness` and a non-object file.

  If a case has no subtest, name it.

### C5: The state machine is ported case for case
- Criterion: 4
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v ./internal/machine/`.
  2. `git show f7fb2cf:stow/factory/.local/share/factory/src/__tests__/machine.test.ts | grep -nE "^\s*test(\.each)?\("`.
  3. Match each reference title from step 2 to a Go test or table row in
     step 1's output. Go writes spaces as `_`.
  4. `grep -n 'Clone()' internal/machine/machine_test.go`.
- Expected:
  - `ok`.
  - Step 2 lists 53 calls, and each one has a Go test or table row named
    after it. List any without one.
  - Both "never mutates its input" tests compare against a `Clone()` taken
    before the call.

### C6: Browser roles get Playwright on both harnesses, other roles get none
- Criterion: 5
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestCommand ./internal/harness/`.
  2. `grep -n 'allow-unrestricted-file-access\|isolated\|headless\|@playwright/mcp' internal/harness/playwright.go internal/harness/command_test.go`.
  3. Read `TestCommandClaudeBrowser` and `TestCommandPiBrowser` in
     `internal/harness/command_test.go`. Give the line of each assertion
     named below.
- Expected:
  - Step 1: `ok`, with `TestCommandClaude`, `TestCommandNoModel`,
    `TestCommandClaudeBrowser`, `TestCommandPi`, `TestCommandPiBrowser` and
    `TestCommandResetsLooseMode` passing.
  - Step 2: `playwright.go` names `@playwright/mcp@0.0.86` with
    `--isolated`, `--headless` and `--allow-unrestricted-file-access`.
  - Step 3: the claude test asserts `--mcp-config <jobDir>/run/playwright.mcp.json`
    and the 12 `mcp__playwright__browser_*` tools. The pi test asserts
    `-e <jobDir>/run/playwright.pi.js` and the 12 tools in `--tools`. Both
    check that the file is mode `0600`, outside the worktree, and holds all
    three flags, `--allow-unrestricted-file-access` included. The
    non-browser tests assert no MCP flag and no file. Name any assertion
    that is missing.

### C7: Agents are detached, killable and reaped, and notifications use the OS tool
- Criterion: 6
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v ./internal/proc/`.
- Expected: `ok`, with these passing:
  - `TestAgentRunsInBackgroundAndKillTakesItsTree`;
  - `TestQuickAgentLeavesExitCode`;
  - `TestExitError`, with the 25-line output keeping the last 20 lines;
  - `TestNotify`.

### C8: Tests that run git never touch the real repo
- Criterion: 7
- Validator: e2e
- Data: none
- Steps:
  1. At the worktree root, run `git status --short && git log --oneline -1`.
  2. `go test -race -count=1 -v -run 'TestTempRepo|TestGitEnvCleared' ./internal/testkit/`.
  3. At the worktree root, run `git status --short && git log --oneline -1`
     again.
- Expected: step 2 prints `ok`, with both tests passing. Step 3 prints the
  same as step 1: the same HEAD, and no change but the untracked `docs/` and
  `.playwright-mcp/`.

### C9: The end-to-end suite ports every reference case
- Criterion: 8
- Validator: e2e
- Data: none. The suite builds its own temp repos and fakes.
- Steps:
  1. `go test -race -count=1 -v ./internal/e2e/`.
- Expected: `ok`, and each of the 12 reference tests passes under its name:
  - `TestE2E`:
    - `happy path: new → human-review → approve → done`;
    - `build-judge CHANGES twice then APPROVE`;
    - `validation ENV once then PASS`;
    - `feedback on done`;
    - `without commandFor a run fails fast and no real agent starts`.
  - `TestPerJobBaseDeliverableAccessUnblockArchive`: its four subtests (the
    stacked job, the report job, the missing access, and discard).
  - `TestTheGrill`: its three subtests, ending with "an answer with no
    pending question, or outside the grill, is refused".

  `TestE2E/NoCommits…`, `TestHarnessIsChosenPerJob` and `TestFailureTail`
  pass too.

### C10: The harness is chosen per job
- Criterion: 9
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run Harness ./internal/e2e/`.
- Expected: `ok`. `TestHarnessIsChosenPerJob` passes its three subtests:
  - pi for every agent, browser roles included;
  - no flag gives claude;
  - an unknown harness fails before any folder, branch or worktree exists.

### C11: Job docs never leave the job folder
- Criterion: 10
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run 'TestE2E/happy' ./internal/e2e/`.
  2. Read the happy-path test in `internal/e2e/e2e_test.go`
     (`t.Run("happy path…`). Give the line of each assertion criterion 10
     lists.
- Expected: `ok`. The test asserts all five:
  - the five docs are in `<jobDir>/docs/`;
  - origin's branch has no `docs/` file and no `docs: … for <id>` commit;
  - `factory-proof/<id>` holds only proof files;
  - the PR body's `Docs:` line has code-span paths and no `](`;
  - task prompts' `Docs:` lines hold absolute `<jobDir>/docs/` paths.

### C12: The proof ref is pushed with --no-verify
- Criterion: 11
- Validator: e2e
- Data: none
- Steps:
  1. Step 1's output from C11.
  2. `grep -n 'no-verify' internal/driver/*.go`.
  3. `grep -n 'factory-proof' internal/e2e/e2e_test.go`.
- Expected:
  - The happy path passes and ends `done`.
  - `--no-verify` appears only in the proof push.
  - The test repo's `pre-push` hook rejects `refs/heads/factory-proof/*`.

### C13: The draft PR opens at the first build push
- Criterion: 12
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run 'TestE2E/(happy|NoCommits)' ./internal/e2e/`.
- Expected: `ok`, and both subtests pass. The happy path asserts that
  `opened draft PR` comes after the first builder's line, and that there is
  exactly one `pr create`. The no-commit test asserts the reason
  `build made no commits ahead of <base>: nothing to open a PR for` and no
  `pr create`.

### C14: A failure's reason keeps the output's tail
- Criterion: 13
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestFailureTail ./internal/e2e/`.
  2. `go test -race -count=1 -v -run Headline ./internal/ui/`.
- Expected: both print `ok`, with `TestFailureTail`, `TestHeadline` and
  `TestRenderStatusHeadlines` passing.

### C15: The dashboard serves on localhost behind its guards
- Criterion: 14
- Validator: e2e
- Data: a scratch git repo,
  `r=$(mktemp -d) && git -C "$r" init -q && git -C "$r" commit -q --allow-empty -m init`.
  A binary in a temp folder, `d=$(mktemp -d) && FACTORY_BIN_DIR="$d" mise run install`.
- Steps:
  1. `go test -race -count=1 -v ./internal/dashboard/`.
  2. Read `TestMarkdownIsSafe` in `internal/dashboard/server_test.go`.
     Give the line of the fixture and of each assertion named below.
  3. Start `"$d/factory" dashboard --repo "$r" --port 0` in the background,
     and note the URL it prints.
  4. `curl -sI http://localhost:<port>/`.
  5. `curl -s -o /dev/null -w '%{http_code}\n' -H 'Host: evil.example' http://localhost:<port>/`.
  6. Stop the server.
- Expected:
  - Step 1: `ok`. Every test passes, among them `TestHostGuard`,
    `TestPostGuards`, `TestDocPathsStayInTheJobFolder`,
    `TestMarkdownIsSafe`, `TestActionsRefuseWhileADriverRuns`,
    `TestEveryResponseCarriesTheSecurityHeaders` and
    `TestPageConfiguresHTMXForTheCSP`.
  - Step 2: `TestMarkdownIsSafe` asserts each rule of criterion 14:
    - raw HTML comes out escaped (`&lt;script&gt;…`, `&lt;img src=x onerror=alert(1)&gt;`,
      `&lt;b onclick=…&gt;`), with no `<script`, `<img src=x`,
      `<b onclick` or `raw HTML omitted`;
    - `bad`, `far`, `javascript:alert(2)`, `enc`, `dec`, `named`, `refd`
      and `nomail` are in no `<a>`, and there is no `href=""`,
      `href="javascript` or `href="//`;
    - the three `mailto:` anchors for `a@b.co`, `<c@d.co>` and
      `[mail](mailto:e@f.co)`, exactly as criterion 14 writes them;
    - kept links (`https://example.com`, the bare GitHub URL,
      `<https://example.com/x>`, the relative `rel` link) carry
      `target="_blank" rel="noopener noreferrer"`, and the relative image
      points at the job's file endpoint.

    Name any rule with no assertion.
  - Step 3 prints `http://localhost:<port>`.
  - Step 4 shows `Content-Security-Policy: default-src 'self'; img-src 'self' data:`
    and `Cache-Control: no-store`.
  - Step 5 prints `403`.

### C16: Chip and title tests pass, and no hand-made chip style is left
- Criterion: 15
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run 'TestBoardChips|TestPageTitleCount' ./internal/dashboard/`.
  2. `grep -n '\.chip' internal/dashboard/web/app.css; echo "exit $?"`.
- Expected: step 1 prints `ok`, with both tests passing. Step 2 prints only
  `exit 1`.

### C17: The tab title counts from the first load, and chips are daisyUI badges
- Criterion: 15
- Validator: e2e
- Data: the demo, fresh seed.
- Steps:
  1. Open `/`. Within a second of the load, before any poll, read
     `document.title`.
  2. Read the class, `title` and text of each chip, and their order, on:
     - the `order-history` card;
     - the `promo-codes` card;
     - the `signup-schema` ticket.
  3. Measure the height of one chip and of another badge on the same card.
     Take a screenshot of the `order-history` and `promo-codes` cards.
  4. Turn on "Show discarded". Count the chips on the `password-reset`,
     `image-cdn` and `graphql-cart` cards, and run
     `document.querySelectorAll('.chip').length`.
  5. Click Approve on the `rate-limit` ticket. Wait for the board to update,
     then reload, and read `document.title` within a second of the load.
- Expected:
  - Step 1: `(5) Software Factory – demo`.
  - `order-history` has a `review` row, in this order:
    - `prod ✓` and `sec ✓`: `badge badge-sm badge-soft badge-success`;
    - `code ✗`: `badge badge-sm badge-soft badge-warning`;
    - `ux …` and `ui …`: `badge badge-sm badge-dash`.

    It has no judge chip.
  - `promo-codes` has only a `validation` row: `e2e ✓` (soft success), then
    `user …` (dash).
  - The `signup-schema` ticket's review row ends with
    `badge badge-sm badge-soft badge-error font-bold`, `judge !`.
  - Every chip's `title` is `<name>: <verdict>`.
  - A chip is the same height as the card's other badges.
  - The done and discarded cards show no chips, and `.chip` matches 0
    elements.
  - Step 5: `(4) Software Factory – demo`.

### C18: The picked file is revealed in the drawer's strip at phone width
- Criterion: 15
- Validator: e2e
- Data: the demo, with `signup-schema`, `search-filters` and `csv-export`
  still waiting (fresh seed if unsure).
- Steps:
  1. Resize the page to 390×844, then open `/`.
  2. Click "Read why" on the `signup-schema` ticket. Don't scroll the strip.
     Take a screenshot.
  3. Read three things from `#drawer-list`: its `scrollLeft`, its
     `getBoundingClientRect()`, and the rect of its
     `[aria-current="true"]` item.
  4. Press Esc. Click "Read why" on the `search-filters` ticket, then repeat
     step 3.
  5. Press Esc. Click "Open logs" on the `csv-export` ticket, then repeat
     step 3.
- Expected:
  - Step 2: the drawer opens on Trips with `trip-1/build-judge.md` picked.
  - Steps 4 and 5: the drawer opens on Trips with
    `trip-1/validation-judge.md` picked, then on Logs with a log picked.
  - Each time, the pick's `left` ≥ the strip's `left` and the pick's `right`
    ≤ the strip's `right`: it is inside the strip's visible box, with no
    scrolling by hand.

### C19: Marco reads the board and "Needs you" at a glance
- Criterion: 15
- Validator: user
- Data: the demo, fresh seed, at 1440×900. The browser's notification
  permission is left undecided.
- Steps:
  1. Open `/`.
  2. Read the header.
  3. Read "Needs you": each ticket's id, feature, what it waits for, how
     long it has waited, and its buttons.
  4. On the `csv-export` failure ticket, open "details".
  5. Read the board's columns and cards.
  6. Turn on "Show discarded", then off.
  7. With "Show discarded" on and the details open, take a screenshot.
- Expected:
  - The header shows `demo`, the counts of running, needs-you (5) and done
    jobs, a green sync dot, "Notify me" and `?`.
  - "Needs you" has five tickets, oldest wait first:
    - grill (`onboarding-checklist`): Discard, plus a hint to answer with
      `factory answer <id>`;
    - review (`rate-limit`): Approve, a Feedback box, Open PR, Discard;
    - escalation (`signup-schema`): the judge's first question inline, then
      Approve, Feedback, Read why, Open PR, Discard;
    - env (`search-filters`): Retry, Approve, Read why, Discard;
    - failure (`csv-export`): the reason's one-line headline, then Retry,
      Open logs, Discard, and no Open PR.
  - "details" shows the reason's tail in a block below the headline.
  - The columns are Discovery, Building, Validation, Deploy and Done. Each
    card shows the id, the feature, the step (with `(k/n)` where the step
    has a count, as in review and validation) and an age.
  - `graphql-cart` shows only while "Show discarded" is on.

### C20: "Read why" and "Open logs" open the drawer, and it keeps working after
- Criterion: 15
- Validator: user
- Data: the demo, with `search-filters`, `signup-schema` and `csv-export`
  still waiting. Open the browser console before step 1.
- Steps:
  1. Click "Read why" on the `search-filters` ticket. Take a screenshot.
  2. Click the Timeline tab, then click the `dark-mode` card on the board.
     Take a screenshot after the tab click.
  3. Press Esc. Click "Read why" on the `signup-schema` ticket, then click
     the Docs tab.
  4. Press Esc. Click "Open logs" on the `csv-export` ticket. Take a
     screenshot.
  5. Click the Trips tab, then the `order-history` card. Take a screenshot
     after the tab click.
  6. Read the console.
- Expected:
  - Step 1 opens the drawer on Trips, with `trip-1/validation-judge.md`
    picked and rendered.
  - Step 3 opens it on Trips, with `trip-1/build-judge.md` picked.
  - Step 4 opens it on Logs, with a log picked and its lines shown.
  - Every tab click shows that tab, and every card click shows that job in
    the drawer, on the last tab used.
  - The console has no `htmx:targetError` and no other error.

### C21: Poll and control-id tests pass
- Criterion: 16
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run 'TestPollSig|TestControlIDs' ./internal/dashboard/`.
  2. Read `TestPollSig` in `internal/dashboard/server_test.go`, and give the
     line of the clock case.
- Expected: `ok`, with both tests passing. `TestPollSig` has a case where
  the clock moves 30 s after a write: the drawer poll gets 204 with an empty
  body, and the board poll with the old `sig` gets 200.

### C22: Polls that find nothing changed answer 204, even right after a write
- Criterion: 16
- Validator: e2e
- Data: the demo. Uses the `rate-limit` job's `job.json`.
- Steps:
  1. Open `/`, and click the `rate-limit` card to open its drawer.
  2. Record the network requests for 20 s.
  3. Touch `rate-limit`'s `job.json`: set `updatedAt` to now (see the demo
     notes above). Note the time.
  4. Record the network requests for 30 s.
  5. Press Esc, then record the network requests for 10 s.
  6. Save the time of the write and the three request lists to the
     evidence file.
- Expected:
  - Step 2: every `/jobs/<id>?…&sig=…` poll answers 204. `/board?sig=…`
    polls answer 204, except at most one 200 a minute, when a shown age
    changes.
  - Step 4: every drawer poll answers 204 with the same `sig`, while the
    card's age counts up. The board's polls may answer 200.
  - Step 5: no `/jobs/` request at all.

### C23: The open drawer refreshes its list in place, and Markdown sizes read in order
- Criterion: 16
- Validator: e2e
- Data: the demo. `csv-export` still lacks `docs/spec.md` and
  `logs/planner-3.log`, and `rate-limit` has its spec. Read the console
  from step 1.
- Steps:
  1. Open the `csv-export` card's drawer. Click the Docs tab, then
     `requirements`.
  2. Write `$D/.factory/jobs/<csv-export id>/docs/spec.md` with
     `# Spec\n\n## Tasks\n\n### T1 Export\n\nStream rows.\n`. Wait 4 s.
     Take screenshots before and after.
  3. Click the Logs tab, then `planner-2`. Copy
     `logs/planner-2.log` to `logs/planner-3.log` in the same job folder,
     and wait 4 s.
  4. Press Esc. Open the `rate-limit` drawer, click Docs, then `spec`.
     Read the computed `font-size` of the rendered doc's body text, `h1`,
     `h2` and `h3`.
  5. Click each tab once, then read the console.
- Expected:
  - Step 1: Docs lists the five docs. `spec` and `test-plan` read "not
    yet".
  - Step 2: without a reload, `spec` turns present. `requirements` stays
    picked, and the view still shows the requirements.
  - Step 3: the picker lists the newest log first. The view shows the end
    of `planner-2`. After the copy, `planner-3` appears at the top, while
    `planner-2` stays picked and its lines stay in the view.
  - Step 4: body 14px, `h1` 20px, `h2` 16px, `h3` 14.5px.
  - Step 5: no CSP error ("Refused to …" or "Content Security Policy").

### C24: Marco moves through the drawer's tabs, by mouse and by keyboard
- Criterion: 16
- Validator: user
- Data: the demo. Uses the `rate-limit`, `dark-mode` and `onboarding-checklist`
  jobs.
- Steps:
  1. Reload the page. Press `j` until the `rate-limit` card is selected,
     then press Enter.
  2. Read Timeline.
  3. Click Docs, then a present doc.
  4. Click Trips, then a file.
  5. Click Logs. Take one screenshot per tab.
  6. With focus on the Logs tab, press → once, then ← twice. Take a
     screenshot of the focused tab.
  7. Click the Docs tab, and note where focus is.
  8. Press Esc, and note where focus is.
  9. Open the drawer from the `onboarding-checklist` ticket. Touch
     `dark-mode`'s `job.json` (see the demo notes) and wait 4 s, so the
     board poll replaces the board. Press Esc. Take a screenshot of the
     focused element.
  10. Open `dark-mode`'s drawer, then Docs, then `tech-discovery`. Read the
      Findings and Risks, and click "Old prototype". Take a screenshot.
- Expected:
  - Step 1 opens the `rate-limit` drawer on Timeline.
  - Timeline lists activity lines with times.
  - Docs lists the five docs as present or "not yet", and a click renders
    the doc as Markdown.
  - Trips lists the trip files, and a click renders one.
  - Logs shows a picker, newest first, and the view at the end of the log.
  - → wraps from Logs to Timeline, and ← from Timeline to Logs. After every
    switch, by key or click, focus is on the active tab.
  - Step 8: focus returns to the `rate-limit` card. Step 9: it returns to
    the `onboarding-checklist` ticket, even though the board was replaced.
  - Step 10: the second Findings bullet reads
    `A review once shipped this in a comment: <img src=x onerror=alert(1)> (it must show as text).`,
    tag included. The `<script>` block shows as code. "Old prototype" looks
    like plain text, and the click neither reloads the page nor closes the
    drawer. No alert opens.

### C25: A poll that changes the drawer keeps focus and scroll, and actions update its header at once
- Criterion: 16
- Validator: user
- Data: the demo. Uses `csv-export` (its `test-plan` missing),
  `signup-schema` and `rate-limit` still waiting.
- Steps:
  1. Open the `csv-export` drawer on Docs. Tab to the `requirements` pick,
     so it has focus without being opened. Take a screenshot.
  2. Write `docs/test-plan.md` into that job's folder. Wait 4 s, and take a
     screenshot.
  3. Open the `signup-schema` drawer on Timeline. Tab to the header's
     Approve. Take a screenshot.
  4. Append a line to that job's `activity.log`: copy its last line and
     change the text. Wait 4 s, and take a screenshot.
  5. Resize to 390×844. Open the `rate-limit` drawer on Trips, and scroll
     the strip sideways to its middle. Take a screenshot.
  6. Write a `note.md` into that job's `trip-2/` folder. Wait 4 s, and take
     a screenshot.
  7. Resize back to 1440×900. In the `signup-schema` drawer, click the
     header's Approve. Take screenshots before and after.
  8. In the `rate-limit` drawer, type a note in the header's Feedback box,
     and send it with ⌘+Enter.
- Expected:
  - Step 2: `test-plan` turns present, and focus is still on the
    `requirements` pick.
  - Step 4: the new line shows on Timeline, and focus is still on Approve.
  - Step 6: `note.md` appears in the strip, and the strip stays scrolled
    where it was.
  - Steps 7 and 8: the drawer header shows the new stage, with the old
    actions gone, without waiting for the next poll.

### C26: Discard-confirm test passes, and the drawer root names no job as a card
- Criterion: 17
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestDiscardConfirm ./internal/dashboard/`.
  2. `grep -n 'data-job' internal/dashboard/templates/drawer.html; echo "exit $?"`.
- Expected: step 1 prints `ok`. Step 2 prints only `exit 1`.

### C27: Discard says what is true, and a refused action shows the server's message
- Criterion: 17
- Validator: e2e
- Data: the demo, with `search-filters`, `onboarding-checklist` and
  `rate-limit` still waiting (C17 approves `rate-limit`, so use a fresh
  seed after it). A `sleep 300` process gives a live pid. The case removes
  the lock file and stops that process when it ends.
- Steps:
  1. Open `/`. Replace `window.confirm` with a function that records its
     message and returns `false`.
  2. Click Discard on the `search-filters` ticket, then on the
     `onboarding-checklist` ticket. Read the recorded messages.
  3. Run `sleep 300 & echo $!`, and write that pid to
     `$D/.factory/jobs/<rate-limit id>/driver.lock`.
  4. Wait until no toast shows. Click Approve on the `rate-limit` ticket,
     and take a screenshot.
  5. Delete `driver.lock`, and stop the `sleep` with `kill <pid>`.
- Expected:
  - Step 2 records these two messages, and both jobs stay:
    - `Discard <search-filters id>? This closes PR #47 and deletes feature/<search-filters id> and its worktree. The job folder stays.`
    - `Discard <onboarding-checklist id>? This deletes feature/<onboarding-checklist id> and its worktree. The job folder stays.`
  - Step 4: a toast shows
    `driver already running for <rate-limit id> (pid <pid>). If it isn't (e.g. after a reboot), delete <path>`,
    and the ticket stays in "Needs you". The console's 409 for that
    request is expected.

### C28: No false toast or notification, and help names the platform's key
- Criterion: 17
- Validator: e2e
- Data: the demo. An init script stubs `window.Notification`, with
  `permission` set to `granted` and a counter on the constructor. A second
  init script, for step 4 only, sets `navigator.platform` to `Linux x86_64`.
- Steps:
  1. Open `/` with the `Notification` stub, and wait until no toast shows.
  2. Open the `onboarding-checklist` drawer, and wait 10 s. Count the
     toasts that appeared and the `Notification` calls. Take a screenshot.
  3. Press Esc, then `?`. Read the "Send the feedback" row, and take a
     screenshot. Press Esc.
  4. Add the platform script, reload, and press `?`. Read the same row, and
     take a screenshot. Read the shortcut hint on a feedback box.
- Expected:
  - Step 2: 0 toasts and 0 notifications.
  - Step 3: the row shows `⌘`, and Esc closes the help.
  - Step 4: the row shows `Ctrl`, and the feedback hint shows `Ctrl` too.

### C29: Marco approves, sends feedback and works by keyboard
- Criterion: 17
- Validator: user
- Data: the demo, fresh seed, at 1440×900.
- Steps:
  1. Press `j` and `k` a few times.
  2. Select the `rate-limit` ticket, and press `f`. Type `jk` into the box.
  3. Click out of the box. Press `?`, then Esc.
  4. Take a screenshot of the board. Click Approve on the `rate-limit`
     ticket, and take a screenshot.
  5. Type a note in the `signup-schema` ticket's Feedback box. Wait 5 s,
     then send it with ⌘+Enter.
  6. Select the `search-filters` ticket, and press `a`.
  7. Click Discard on the `csv-export` ticket, and cancel the confirm.
- Expected:
  - Step 1: the selection moves across tickets and cards, with a visible
    focus ring.
  - Step 2: `f` focuses the `rate-limit` Feedback box. The typed `jk` goes
    into the box and doesn't move the selection.
  - Step 3: `?` opens the help, and Esc closes it.
  - Step 4: the ticket leaves "Needs you" without a reload. One toast
    reads `<rate-limit id>: human-review → finalize`. The title count drops
    to `(4)`.
  - Step 5: the note survives the polls, and ⌘+Enter sends it. A toast reads
    `<signup-schema id>: needs-human → …`.
  - Step 6: `search-filters` is approved. It moves into review, which
    waits on Marco, so its toast is `<search-filters id> needs you` (the
    reference's rule for a move into a waiting state), and it stays in
    "Needs you" as a review ticket.
  - Step 7: a confirm asks before anything happens. Cancel leaves
    `csv-export` in place.
  - No toast appears that isn't a stage change, a refusal, or a job newly
    needing Marco.

### C30: No TypeScript or Bun file is left in the factory package
- Criterion: 18
- Validator: e2e
- Data: none
- Steps:
  1. At the worktree root:
     `git ls-files stow/factory | grep -E '\.ts$|(^|/)(package\.json|bun\.lock|tsconfig\.json)$|^stow/factory/\.local/bin/'; echo "exit $?"`.
  2. `git ls-files stow/factory | head -50`.
- Expected: step 1 prints only `exit 1`. Step 2 lists Go, Markdown, assets
  and config files, with no `.ts` file.

### C31: The binary has every command and no attach
- Criterion: 19
- Validator: e2e
- Data: a binary in a temp folder.
- Steps:
  1. `d=$(mktemp -d) && FACTORY_BIN_DIR="$d" mise run install && "$d/factory" --help`.
  2. `"$d/factory" new --help`.
  3. `"$d/factory" attach; echo "exit $?"`.
- Expected:
  - Step 1 lists `answer`, `approve`, `dashboard`, `discard`, `feedback`,
    `logs`, `new`, `run`, `status` and `unblock`.
  - Step 2 shows `--harness`.
  - Step 3 prints `factory: unknown command "attach" …` and `exit 1`.

### C32: mise run install builds a static binary, into FACTORY_BIN_DIR only
- Criterion: 20
- Validator: e2e
- Data: a temp folder. `~/.local/bin` is never written.
- Steps:
  1. `ls -la ~/.local/bin/factory`.
  2. `grep -nE '^(go|golangci-lint|lefthook|"github:tailwindlabs/tailwindcss") =' mise.toml`.
  3. `d=$(mktemp -d) && FACTORY_BIN_DIR="$d" mise run install && "$d/factory" --help | head -3`.
  4. `mise tasks info install`.
  5. `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$d/factory-linux" ./cmd/factory && file "$d/factory-linux"`.
  6. `ls -la ~/.local/bin/factory`.
- Expected:
  - Step 2 shows exact versions: `go = "1.27.4"`, `golangci-lint`,
    `lefthook` and `"github:tailwindlabs/tailwindcss"`.
  - Step 3 succeeds and prints the help.
  - Step 4 shows `${FACTORY_BIN_DIR:-$HOME/.local/bin}`.
  - Step 5 reports a statically linked ELF 64-bit x86-64 executable.
  - Steps 1 and 6 print the same line.

### C33: lefthook checks only the module's Go files and installs nothing
- Criterion: 21
- Validator: e2e
- Data: none. Never run `lefthook install`.
- Steps, at the worktree root:
  1. `ls "$(git rev-parse --git-common-dir)/hooks" && git status --short`.
  2. `lefthook validate`.
  3. `lefthook dump`.
  4. `lefthook run pre-commit --all-files --no-auto-install --no-stage-fixed`.
  5. `lefthook run pre-push --all-files --no-auto-install`.
  6. `lefthook run pre-commit --file README.md --no-auto-install`.
  7. `ls "$(git rev-parse --git-common-dir)/hooks" && git status --short`.
- Expected:
  - Step 2 passes.
  - Step 3 shows the `factory fmt` and `factory lint` pre-commit jobs and
    the `factory test` pre-push job, each with
    `root: stow/factory/.local/share/factory/` and `glob: "*.go"`.
  - Step 4 runs both pre-commit jobs, and they pass.
  - Step 5 runs `factory test`, and it passes.
  - Step 6 skips every job.
  - Step 7 prints the same as step 1: the same hooks, and no change but the
    untracked `docs/` and `.playwright-mcp/`.

### C34: Tidy, format, vet, lint and tests are clean
- Criterion: 22
- Validator: e2e
- Data: none
- Steps:
  1. `mise run check; echo "exit $?"`.
  2. `go test -race -count=1 ./...`.
- Expected:
  - Step 1 ends `exit 0`:
    - `go mod tidy -diff`, `golangci-lint fmt --diff` and `go vet ./...`
      print nothing;
    - `golangci-lint run ./...` prints `0 issues.`;
    - every `go test -race` package is `ok`.
  - Step 2: every package is `ok`, `internal/git` included.

### C35: Docs, skills and roles change only where the Go CLI or PR #5 needs it
- Criterion: 23
- Validator: e2e
- Data: none
- Steps:
  1. At the worktree root, run each of these:
     - `git diff --stat origin/main...HEAD -- stow/factory/.local/share/factory/roles/`
     - `git diff --stat 8f48079 HEAD -- stow/factory/.local/share/factory/roles/`
     - `git diff 8f48079 HEAD -- stow/factory/.local/share/factory/roles/`
     - `git diff --stat origin/main 8f48079 -- stow/factory/.local/share/factory/roles/`
     - `grep -n bun AGENTS.md README.md stow/claude/.claude/skills/factory/SKILL.md stow/pi/.pi/agent/skills/factory/SKILL.md`
     - `grep -n -E 'mise run (check|demo|install)|Blueprint|no-auto-install|localhost|tidy|lefthook' AGENTS.md`
     - `grep -n -E 'mise run install|--harness pi' stow/claude/.claude/skills/factory/SKILL.md stow/pi/.pi/agent/skills/factory/SKILL.md`
  2. In the module folder:
     `grep -n -E 'deps\.Deps|app\.Deps|tidy|mailto|escaped|TMPDIR|allow-unrestricted' README.md`.
  3. Read the package `README.md`'s section headings.
- Expected:
  - The first diff lists 21 files: `_common.md` and the 20 roles. The
    fourth diff, PR #5's own change to the roles, lists the same 20 roles
    and `_common.md`.
  - The diff against `8f48079` touches only `_common.md`, in one hunk: its
    `Docs` line, which says the docs are in the job folder.
  - `bun` appears only on `task-pipeline` lines (and the `mise` stow row,
    unchanged from `main`, which serves `task-pipeline`).
  - `AGENTS.md` names:
    - `mise run check`, `mise run demo`, `localhost`, `lefthook.yml` and
      `--no-auto-install`;
    - a `## Blueprint` pointing at the package README;
    - `lefthook install`, and `mise run install` without
      `FACTORY_BIN_DIR`, among the commands agents never run;
    - tidy in the `stow/factory/` validation row.
  - Both skills say `mise run install` and `--harness pi`.
  - The README:
    - names `deps.Deps` in `internal/deps`, has no `app.Deps`, and names
      `go mod tidy -diff` on its checks line;
    - says, in its "Dashboard" convention, that raw HTML shows as escaped
      text, that a link whose destination isn't http(s), `mailto:`,
      relative or `#` shows as its label, and that an email address is a
      `mailto:` link;
    - says each agent run gets its own scratch folder,
      `run/<role>-<n>.sh.tmp`, as `TMPDIR`, deleted after the run;
    - lists `--allow-unrestricted-file-access` among the Playwright flags.
  - The README covers each of these:
    - the commands with `--harness`;
    - the config keys and the merge rule;
    - the state;
    - browser roles, with the two pi notes;
    - install, checks, tests and the demo;
    - the conventions and the switch-over steps.

### C36: factory answer shows the real cause when a job can't be loaded
- Criterion: 25
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestGrillTurnErrors ./internal/driver/`.
- Expected: `ok`. Three cases pass:
  - no `job.json` gives `no job <id> (see: factory status)`;
  - the config error holds the file's path and the key, and no `no job`;
  - `"version": 2` gives the load error, with no `no job`.

### C37: A stopped job writes its full reason to driver.log
- Criterion: 26
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestStopLogsFullReason ./internal/driver/`.
- Expected: `ok`.

### C38: Color has one rule
- Criterion: 27
- Validator: e2e
- Data: none
- Steps:
  1. `go test -race -count=1 -v -run TestUseColor ./internal/tail/`.
  2. `grep -rn -E 'func (paint|useColor|isTerminal)\b' internal/cli; echo "exit $?"`.
  3. `grep -rn ModeCharDevice internal --include='*.go'`.
  4. `grep -n NO_COLOR internal/tail/tail_test.go`.
- Expected:
  - Step 1: `ok`, with rows for:
    - a terminal and no variable;
    - `NO_COLOR` set to `1` and to `""` on a terminal;
    - `FORCE_COLOR=1` on a non-terminal, with and without `NO_COLOR=1`;
    - `FORCE_COLOR=0` on a terminal and off one.
  - Step 2 prints only `exit 1`.
  - Step 3 prints one line, in `internal/tail`.
  - Step 4 shows the rows setting `NO_COLOR` through a map.

### C39: Each domain list is defined once, and dead code is gone
- Criterion: 28
- Validator: e2e
- Data: none
- Steps:
  1. `grep -rn -E '\b(docKinds|lenses|validators|harnesses) *=' internal --include='*.go' | grep -v _test.go; echo "exit $?"`.
  2. `grep -rn -E '!= config\.(Claude|Pi)' internal --include='*.go'; echo "exit $?"`.
  3. `go doc ./internal/job DocKinds && go doc ./internal/config Harnesses && go doc ./internal/config Harness.Valid`.
  4. `grep -rn CommitPaths internal; echo "exit $?"`.
- Expected:
  - Steps 1, 2 and 4 each print only `exit 1`.
  - Step 3 prints three declarations.

### C40: A doc's raw HTML is text, an unsafe link is plain, and links open in a new tab
- Criterion: 29
- Validator: e2e
- Data: the demo. An init script replaces `window.alert` with a counter.
  Read the console from step 1.
- Steps:
  1. Open `/`. Open `dark-mode`'s drawer, then Docs, then `tech-discovery`.
     Take a screenshot.
  2. Read the second Findings bullet's text, and the `<pre>` block's text.
  3. Read the first Risks bullet's `outerHTML`.
  4. Click "Old prototype". Read the page URL, whether the drawer is open,
     and the alert counter.
  5. Click "the issue". Read the browser tool's tab list. Switch back to
     the dashboard's tab, and take a screenshot.
  6. Press Esc. Open `search-filters`' drawer, then Trips, then
     `validation-e2e.env1.md`. Read the `<a>` `outerHTML` of
     `https://qa-47.shop.acme.dev`.
  7. Click that link. Read the tab list. Switch back to the dashboard's
     tab, and take a screenshot.
  8. Read the console.
- Expected:
  - Step 2: the bullet reads
    `A review once shipped this in a comment: <img src=x onerror=alert(1)> (it must show as text).`,
    tag included. The block holds the `<script>…</script>` line as code.
  - Step 3: "Old prototype" is text in the `<li>`, with no `<a>` around it.
    "the issue" is
    `<a href="https://github.com/acme/shop/issues/311" target="_blank" rel="noopener noreferrer">`.
  - Step 4: the URL is unchanged, the drawer is still open on the doc, and
    the counter is 0.
  - Step 5: the tab list has one more tab. The new tab may fail to load
    (the hosts are fake); what counts is that it opened. The dashboard's
    tab still has its drawer open on the doc.
  - Step 6: `<a href="https://qa-47.shop.acme.dev" target="_blank" rel="noopener noreferrer">https://qa-47.shop.acme.dev</a>`.
  - Step 7: as step 5, with the drawer open on that file.
  - Step 8: no CSP error ("Refused to …" or "Content Security Policy").

### C41: The drawer keeps each tab's pick and opens on the last tab used
- Criterion: 30
- Validator: e2e
- Data: the demo, fresh seed. Uses `rate-limit`, `order-history`,
  `signup-schema` and `csv-export`.
- Steps:
  1. Open `/`, then `rate-limit`'s drawer. Click Docs, then `design`. Take
     a screenshot.
  2. Click Timeline, then Docs. Take a screenshot. From the network list,
     save the URL of the request that brought Docs back.
  3. Click Trips, and pick a file other than the one picked by default.
     Focus the Trips tab, press →, then ←. Take a screenshot.
  4. Press Esc. Click the `order-history` card. Take a screenshot.
  5. Press Esc. Open `rate-limit` again, and read the pick on Docs and on
     Trips.
  6. Press Esc. Click "Read why" on the `signup-schema` ticket, and note
     the tab and pick. Press Esc. Click "Open logs" on the `csv-export`
     ticket, and note the tab.
  7. In the module folder:
     `grep -n 'tab=timeline' internal/dashboard/templates/job.html internal/dashboard/static/app.js; echo "exit $?"`.
- Expected:
  - Step 2: `design` is still picked and shown. The request URL holds
    `tab=docs` and `pick=` naming `design`.
  - Step 3: the same file is picked and shown after the round trip.
  - Step 4: `order-history` opens on Trips, with its own default pick, not
    the file picked on `rate-limit`.
  - Step 5: each tab shows its default pick, not `design` or the file from
    step 3.
  - Step 6: "Read why" opens Trips at `trip-1/build-judge.md`, and "Open
    logs" opens Logs, whatever tab was used before.
  - Step 7 prints only `exit 1`.

### C42: Marco glances at another tab and finds his doc where he left it
- Criterion: 30
- Validator: user
- Data: the demo, at 1440×900. Uses `rate-limit` and `order-history`.
- Steps:
  1. Open `rate-limit`'s drawer. Read `design` on Docs, and scroll partway
     down it.
  2. Click Timeline to check what happened last, then go back to Docs.
  3. On Trips, read `trip-1/review-security.md`. Use ← and → to visit Logs
     and come back to Trips.
  4. Close the drawer, and open the `order-history` card.
  5. Close it, and open `rate-limit` again.
- Expected:
  - Step 2: Docs shows `design` again, picked.
  - Step 3: Trips shows `trip-1/review-security.md` again.
  - Step 4: the drawer opens on Trips, the last tab used, at
    `order-history`'s own default file.
  - Step 5: each tab is back at its default pick.

### C43: An action that can't reach the dashboard says so
- Criterion: 31
- Validator: e2e
- Data: the demo, with `search-filters` and `rate-limit` still waiting
  (fresh seed if unsure). This case stops the demo: run it last, or restart
  the demo after it.
- Steps:
  1. Open `/`, and wait until no toast shows.
  2. Stop the demo process you started, with `kill <pid>` (the page stays
     open).
  3. Click Approve on the `search-filters` ticket. Read the toast's title
     and text, and whether the button is enabled. Take a screenshot that
     shows the toast and the header's dot.
  4. Type `check the 502` into the `rate-limit` ticket's Feedback box, and
     send it with ⌘+Enter. Read the toast, and the box's value. Take a
     screenshot.
- Expected:
  - Step 3: an error toast titled `Not done` reads
    `approve <search-filters id>: can't reach the dashboard`. The button is
    enabled again. The dot is red, "Reconnecting…".
  - Step 4: the toast reads
    `feedback <rate-limit id>: can't reach the dashboard`, and the box
    still holds `check the 502`.
  - The console's `ERR_CONNECTION_REFUSED` lines are expected.

### C44: An email address in a doc is a mailto link over its text
- Criterion: 32
- Validator: e2e
- Data: the demo. Use the headless browser tool, so a `mailto:` click never
  reaches a mail app. Read the console from step 1.
- Steps:
  1. Open `/`, then `dark-mode`'s drawer, then Docs, then
     `tech-discovery`. Take a screenshot of the Risks section.
  2. Read the second Risks bullet's text and `outerHTML`.
  3. Read the first Risks bullet's `outerHTML`.
  4. Read the computed `color` and `text-decoration-line` of the
     `design@acme.dev` link and of "the issue".
  5. Click `design@acme.dev`. Read the tab list, then the dashboard's tab
     URL, whether its drawer is open on the doc, and whether a toast shows.
     Take a screenshot of the dashboard's tab.
  6. Read the console.
- Expected:
  - Step 2: the text is
    `Token names need sign-off from design@acme.dev or brand@acme.dev.`
    The HTML holds
    `<a href="mailto:design@acme.dev" target="_blank" rel="noopener noreferrer">design@acme.dev</a>`
    and
    `<a href="mailto:brand@acme.dev" target="_blank" rel="noopener noreferrer">brand@acme.dev</a>`.
  - Step 3: "Old prototype" is still text, with no `<a>`.
  - Step 4: both links have the same color and underline as "the issue".
  - Step 5: the dashboard's tab has the same URL, its drawer is open on
    tech discovery, and no toast shows. A new tab may open empty, or none
    at all; either passes.
  - Step 6: no CSP error.

### C45: Marco reads a doc and the email addresses are links he can use
- Criterion: 32
- Validator: user
- Data: the demo, at 1440×900, then 390×844.
- Steps:
  1. Open `dark-mode`'s drawer, then Docs, then `tech-discovery`. Read the
     Risks section.
  2. Hover `design@acme.dev`, then `brand@acme.dev`.
  3. Tab through the doc's links until one address has focus.
  4. Click `design@acme.dev`, then come back to the dashboard.
  5. Resize to 390×844, and read the same bullet.
  6. Take a screenshot at each width.
- Expected:
  - Both addresses read as links, styled like "the issue", with their text
    unchanged. "Old prototype" still reads as plain text.
  - Hover shows the pointer and the link's hover style. Focus shows a
    visible ring.
  - After the click the dashboard is where Marco left it: drawer open on
    the doc, no toast, no reload.
  - At 390 px the bullet wraps inside the drawer, with no sideways scroll
    of the page.

### C46: DeleteBranch fails when origin's delete fails, and treats only a missing remote ref as gone
- Criterion: 33
- Validator: e2e
- Data: none. The tests build their own temp repos with `testkit.TempRepo`.
- Steps:
  1. `go test -race -count=1 -v -run TestDeleteBranch ./internal/git/`.
  2. `grep -n 'remoteGone *=' internal/git/git.go`.
  3. Read `TestDeleteBranch` in `internal/git/git_test.go`. Give the line
     of each assertion named below.
- Expected:
  - Step 1: `ok`, with these five subtests passing:
    - `pushed_branch_is_gone_here_and_on_origin`;
    - `never_pushed_branch_is_gone_locally`;
    - `origin's_delete_failure_is_an_error`;
    - `unmarked_branch_is_refused`;
    - `proof_ref_is_gone_from_origin`.
  - Step 2 prints one line. Its pattern holds `remote ref does not exist`
    and not `not found`.
  - Step 3: the subtests assert what criterion 33 lists:
    - the pushed branch is gone locally and on origin, and the call returns
      nil;
    - the never-pushed branch is gone locally, and the call returns nil;
    - the delete-failure subtest uses a runner that wraps
      `proc.RealRunner` and answers only `git push origin --delete`, with
      exit 128 and `remote: Repository not found.`. The call returns a
      `*proc.ExitError` whose text holds `Repository not found`;
    - the plain `git branch` subtest gets an error holding
      `the factory did not create it`, and the branch is still there,
      locally and on origin;
    - the proof ref, pushed from an orphan commit and absent locally, is
      gone from origin, and the call returns nil.

    Name any assertion that is missing.

### C47: Rebase reports a conflict only for a real conflict
- Criterion: 34
- Validator: e2e
- Data: none. The tests build their own temp repos.
- Steps:
  1. `go test -race -count=1 -v -run TestRebase ./internal/git/`.
  2. `grep -n CONFLICT internal/git/git.go; echo "exit $?"`.
  3. Read `TestRebase` in `internal/git/git_test.go`. Give the line where
     it sets `rebase.autoStash` to `false`, and the line of each assertion
     named below.
- Expected:
  - Step 1: `ok`, with these four subtests passing:
    - `clean_rebase`;
    - `conflict_is_aborted`;
    - `dirty_tree_is_an_error,_not_a_conflict`;
    - `missing_base_is_an_error`.
  - Step 2 prints only `exit 1`.
  - Step 3: the subtests assert what criterion 34 lists:
    - the clean rebase gives conflict false and a nil error, and
      `origin/<base>` is an ancestor of HEAD;
    - the conflict gives conflict true and a nil error. HEAD is the
      branch's commit from before, and neither `rebase-merge` nor
      `rebase-apply` exists at its `git rev-parse --git-path`;
    - the dirty tree gives conflict false and a `*proc.ExitError`. The
      unstaged change is still in the file, and HEAD is unchanged;
    - the missing base gives conflict false and an error.

    Name any assertion that is missing.

### C48: CreateWorktree marks its branch, and Push keeps to the factory's branches with a lease
- Criterion: 35
- Validator: e2e
- Data: none. The tests build their own temp repos.
- Steps:
  1. `go test -race -count=1 -v -run 'TestCreateWorktree|TestPush' ./internal/git/`.
  2. Read `TestCreateWorktree` and `TestPush` in `internal/git/git_test.go`.
     Give the line of each assertion named below.
- Expected:
  - Step 1: `ok`. `TestCreateWorktree` passes, and `TestPush` passes both
    subtests: `marked_branch_reaches_origin,_force_replaces_it` and
    `unmarked_branch_is_refused`.
  - Step 2: the tests assert what criterion 35 lists:
    - `CreateWorktree` makes the worktree on a new branch at
      `origin/<base>`, and sets `branch.<name>.factory` to `true`;
    - a marked branch's new commit reaches origin;
    - after an amend, `Push` without force returns a `*proc.ExitError` and
      origin keeps the old commit. With force, origin has the amended one;
    - a plain `git branch` branch is refused with an error holding
      `the factory did not create it`, and origin has no such branch.

    Name any assertion that is missing.

### C49: factoryOnly says why proof refs skip the marker check
- Criterion: 36
- Validator: e2e
- Data: none
- Steps:
  1. `grep -n -B8 -A2 'factory-proof/' internal/git/git.go`.
  2. `git show 97189f2:stow/factory/.local/share/factory/internal/git/git.go | grep -n -A2 'HasPrefix(branch, "factory-proof/")'`.
- Expected:
  - Step 1: a comment just above the `factory-proof/` check says three
    things:
    - the driver pushes proof refs straight to origin from an orphan
      commit (`pushProof` in `internal/driver/pr.go`), so `CreateWorktree`
      never marks them;
    - they carry only proof files;
    - only `Discard` deletes one, for its own job id.
  - Step 2: the check from before the fix,
    `if strings.HasPrefix(branch, "factory-proof/") { return nil }`, is the
    same as the one step 1 shows. The check is unchanged.

### C50: No doc of this job is on the branch, and the worktree keeps all five
- Criterion: 37
- Validator: e2e
- Data: none
- Steps, at the worktree root:
  1. `git ls-tree -r --name-only HEAD -- docs/`.
  2. `git ls-tree -r --name-only HEAD -- docs/ | grep -v '^docs/test-plans/rewrite-factory-golang.md$'; echo "exit $?"`.
  3. `git diff --stat origin/main...HEAD -- docs/`.
  4. `ls docs/*/rewrite-factory-golang.md`.
- Expected:
  - Step 1 prints nothing, or only `docs/test-plans/rewrite-factory-golang.md`.
    The TS factory driving this job commits that test plan after the build,
    which criterion 37 allows.
  - Step 2 prints only `exit 1`.
  - Step 3 lists no file, or only that test plan.
  - Step 4 lists five files: the design doc, requirements, spec, tech
    discovery and test plan, each named `rewrite-factory-golang.md`.

### C51: Every role has the edit tool, and _common.md has PR #5's rules
- Criterion: 38
- Validator: e2e
- Data: none
- Steps:
  1. `grep -L '^tools: \[read, grep, glob, bash, edit, write\]$' roles/[a-z]*.md`.
  2. `grep -l '^tools:' roles/[a-z]*.md | wc -l`.
  3. `grep -n -A5 '^- Never write a file other' roles/_common.md`.
  4. `grep -n 'use the system temp folder' roles/_common.md; echo "exit $?"`.
  5. `git diff 8f48079 HEAD -- roles/`.
- Expected:
  - Step 1 prints no file name.
  - Step 2 prints `27`.
  - Step 3 shows, in the `## Never` list:
    - put scratch work in `$TMPDIR`; each run gets its own, and the factory
      deletes it afterwards, so don't clean it up;
    - `rm -rf` is blocked;
    - change files with the edit tool, not with python, perl or sed
      scripts;
    - stop any server or background process you started, with
      `kill <pid>`.
  - Step 4 prints only `exit 1`.
  - Step 5 shows one hunk, in `_common.md`: its `Docs` line, which says the
    docs are in the job folder.

### C52: Each agent run gets its own scratch folder, and the exit code survives its removal
- Criterion: 39
- Validator: e2e
- Data: none. `TestRunScriptScratch` runs real bash in temp folders.
- Steps:
  1. `go test -race -count=1 -v -run 'TestWriteRunScript|TestRunScriptScratch' ./internal/proc/`.
  2. Read both tests in `internal/proc/proc_test.go`. Give the line of each
     assertion named below.
- Expected:
  - Step 1: `ok`, with both tests passing.
  - Step 2: `TestWriteRunScript` asserts the script's lines in this order:
    1. the shebang;
    2. `set -o pipefail`;
    3. the `cd … || { echo 97 > …; exit 97; }` line;
    4. `mkdir -p <tmp> && export TMPDIR=<tmp> PLAYWRIGHT_MCP_OUTPUT_DIR=<tmp>/playwright`,
       with `<tmp>` the single-quoted `<script>.tmp`;
    5. the command with its `tee` and `tail` pipes;
    6. `status="${PIPESTATUS[0]}"`;
    7. `rm -rf <tmp>`;
    8. `echo "$status" > <done>`.
  - `TestRunScriptScratch` runs, through `InlineSpawner` with
    `proc.RealRunner`, a command that writes `$TMPDIR` and
    `$PLAYWRIGHT_MCP_OUTPUT_DIR` to a file outside the scratch folder,
    creates a file in `$TMPDIR`, and exits 3. It asserts:
    - the done file holds `3`;
    - the two values are `<script>.tmp` and `<script>.tmp/playwright`;
    - `<script>.tmp` is gone.

    Name any assertion that is missing.

### C53: Real claude agents leave no scratch folder behind
- Criterion: 39
- Validator: e2e
- Data: C1's job, after it ends (at `done`, or wherever it stopped). Read
  only. Change nothing in `$S`.
- Steps:
  1. `ls -la "$S/repo/.factory/jobs/<id>/run/"`.
  2. `find "$S/repo/.factory/jobs/<id>/run" -name '*.sh.tmp'; echo "found: $?"`.
  3. `grep -h -E '^(mkdir|rm -rf|status=|echo "\$status")' "$S/repo/.factory/jobs/<id>/run/"*.sh | sort | uniq -c | head -20`.
  4. `for f in "$S/repo/.factory/jobs/<id>/done/"*; do printf '%s %s\n' "$(basename "$f")" "$(cat "$f")"; done`.
- Expected:
  - Step 1 lists the run scripts (`<role>-<n>.sh`), plus
    `playwright.mcp.json` if a browser role ran, and no `.sh.tmp` folder.
  - Step 2 prints only `found: 0`, and no path.
  - Step 3: every script has the `mkdir -p '…sh.tmp' && export TMPDIR=…`
    line, `status="${PIPESTATUS[0]}"`, `rm -rf '…sh.tmp'` and
    `echo "$status" > …`. Each line's count matches the number of scripts.
  - Step 4: each done file holds the agent's exit code, `0` for the agents
    that finished their step.

## Not covered
- A browser role on `--harness pi` driving a live browser (requirement 6).
  This job has no pi access (requirements, Access), so only the command
  lines and the generated extension check it (C6). The manual check belongs
  in the PR's "Before merging" note.
- A browser role saving a screenshot outside the worktree through
  `--allow-unrestricted-file-access` in a live run. C1's job has no dev
  server, so its e2e validator may not open a browser. C6 checks that the
  flag reaches the server's arguments, and C53 checks the scratch folder
  that `PLAYWRIGHT_MCP_OUTPUT_DIR` points into.
- The PR's "Before merging" note (requirement 19). The summarizer writes it
  after validation, so no validator can see it.
- Running the binary on the NixOS hosts. No Linux host is reachable, so C32
  cross-compiles for `linux/amd64` and checks the binary is static.
- `notify-send` on Linux. C7 checks it only with a fake runner, since the
  validators run on macOS.
- What a `mailto:` click does outside the browser (opening Marco's mail
  app). The validators use a headless browser with no mail handler, so C44
  and C45 check only that the link is right and the dashboard stays put.
