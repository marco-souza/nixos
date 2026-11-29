package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

// marker is left in the repo by a seed: the only sign that wiping its
// .factory folder is safe.
const marker = ".factory-demo"

var allPass = map[string]string{"product": "PASS", "security": "PASS", "code": "PASS", "ux": "PASS", "ui": "PASS"}

func pr(n int) string { return fmt.Sprintf("https://github.com/acme/shop/pull/%d", n) }

// seed is one demo job: its state, docs, trip files, logs and activity.
type seed struct {
	slug, feature string
	minutes       float64
	// mod sets the state on top of a job at the start of the grill.
	mod   func(j *job.Job, jobDir string)
	docs  map[string]string
	trips []map[string]string
	files map[string]string
	logs  [][2]string // name, body: the newest last
	log   string
}

func rec(cycle, trip int, f func(*job.TripRecord)) job.TripRecord {
	t := job.TripRecord{Cycle: cycle, Trip: trip, Reviews: map[string]string{}, Validations: map[string]string{}}
	if f != nil {
		f(&t)
	}
	return t
}

func with(m map[string]string, k, v string) map[string]string {
	c := map[string]string{}
	for a, b := range m {
		c[a] = b
	}
	c[k] = v
	return c
}

// seedRepo replaces <repo>/.factory with the demo jobs and returns how many.
// It refuses a non-empty folder that an earlier seed did not leave.
func seedRepo(repo string, now time.Time) (int, error) {
	if entries, err := os.ReadDir(repo); err == nil && len(entries) > 0 {
		if _, err := os.Stat(filepath.Join(repo, marker)); err != nil {
			return 0, fmt.Errorf("refusing to seed %s: it isn't empty and has no %s file from an earlier seed", repo, marker)
		}
	}
	if err := os.MkdirAll(repo, 0o750); err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(repo, marker), []byte("Seeded by the demo; seeding again replaces .factory/ here.\n"), 0o600); err != nil {
		return 0, err
	}
	if err := os.RemoveAll(filepath.Join(repo, ".factory")); err != nil {
		return 0, err
	}
	seeds := seeds(now)
	for i, s := range seeds {
		if err := s.write(repo, i+1, now); err != nil {
			return 0, fmt.Errorf("seed %s: %w", s.slug, err)
		}
	}
	return len(seeds), nil
}

func (s seed) write(repo string, slot int, now time.Time) error {
	ago := func(m float64) time.Time { return now.Add(-time.Duration(m * float64(time.Minute))) }
	id := now.Format("060102") + "-" + s.slug
	p := job.NewPaths(repo, id)
	j := job.New(job.NewArgs{ID: id, Branch: "feature/" + id, Base: "main", Feature: s.feature, Repo: repo, Harness: config.Claude, Slot: slot, Now: ago(s.minutes)})
	j.WaitingFor, j.WaitingSince = "", nil
	s.mod(&j, p.JobDir)
	if err := job.Save(p.JobFile, &j, ago(1)); err != nil {
		return err
	}
	if err := os.MkdirAll(j.Worktree, 0o750); err != nil {
		return err
	}
	put := func(file, body string, mtime time.Time) error {
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(strings.TrimRight(body, "\n")+"\n"), 0o600); err != nil {
			return err
		}
		return os.Chtimes(file, mtime, mtime)
	}
	for kind, body := range s.docs {
		if err := put(p.Doc(kind), body, now); err != nil {
			return err
		}
	}
	for i, files := range s.trips {
		for name, body := range files {
			if err := put(filepath.Join(p.TripDir(i+1), name), body, now); err != nil {
				return err
			}
		}
	}
	for name, body := range s.files {
		if err := put(filepath.Join(p.JobDir, name), body, now); err != nil {
			return err
		}
	}
	for i, l := range s.logs {
		if err := put(filepath.Join(p.LogsDir, l[0]+".log"), l[1], ago(float64(len(s.logs)-i))); err != nil {
			return err
		}
	}
	return put(p.ActivityLog, s.log, now)
}

// history is the activity log of a walk through stages, spread from fromMin
// to toMin minutes ago, plus extra lines.
func history(now time.Time, stages []string, fromMin, toMin float64, verdicts map[int]string, extra ...[2]any) string {
	type line struct {
		min  float64
		text string
	}
	var lines []line
	for _, e := range extra {
		lines = append(lines, line{e[0].(float64), e[1].(string)})
	}
	step := (fromMin - toMin) / float64(max(1, len(stages)-1))
	roles := map[string]string{
		"requirements": "requirements", "tech-discovery": "tech-discoverer", "design": "designer",
		"discovery-review": "discovery-reviewer", "planning": "planner", "build": "builder-backend",
		"review": "reviewer-code", "build-judge": "build-judge", "test-planning": "test-planner",
		"validation": "validator-e2e", "validation-judge": "validation-judge", "finalize": "summarizer",
	}
	for i := 0; i < len(stages)-1; i++ {
		at := fromMin - float64(i)*step
		if role := roles[stages[i]]; role != "" {
			v := verdicts[i]
			if v == "" {
				v = "ok"
			}
			lines = append(lines, line{at, "start " + role + " (claude sonnet)"}, line{at - step*0.8, role + ": " + v})
		}
		lines = append(lines, line{at - step*0.85, stages[i] + " → " + stages[i+1]})
	}
	slices.SortStableFunc(lines, func(a, b line) int {
		switch {
		case a.min > b.min:
			return -1
		case a.min < b.min:
			return 1
		}
		return 0
	})
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = now.Add(-time.Duration(l.min*float64(time.Minute))).Format("15:04:05") + " " + l.text
	}
	return strings.Join(out, "\n")
}

// A step of a claude log: text, or a tool call that may fail.
type step struct {
	text, tool, arg, key, err string
}

func talk(t string) step              { return step{text: t} }
func tool(name, key, arg string) step { return step{tool: name, key: key, arg: arg} }
func toolErr(name, key, arg, e string) step {
	return step{tool: name, key: key, arg: arg, err: e}
}

// claudeLog is a claude stream-json log, with a closing result once the agent
// finished (result "max_turns" is the failure).
func claudeLog(steps []step, result string) string {
	sid := "session-demo"
	var ev []any
	ev = append(ev, map[string]any{"type": "system", "subtype": "init", "cwd": "/repo/.factory/job", "session_id": sid, "model": "claude-sonnet-4-5"})
	for i, s := range steps {
		if s.text != "" {
			ev = append(ev, map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": s.text}}}})
			continue
		}
		id := fmt.Sprintf("toolu_%d", i)
		ev = append(ev,
			map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id, "name": s.tool, "input": map[string]any{s.key: s.arg}}}}},
			map[string]any{"type": "user", "session_id": sid, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": s.err != "", "content": cmp(s.err, "ok")}}}},
		)
	}
	switch result {
	case "":
	case "max_turns":
		ev = append(ev, map[string]any{"type": "result", "subtype": "error_max_turns", "is_error": true, "duration_ms": 45000, "session_id": sid})
	default:
		ev = append(ev, map[string]any{"type": "result", "subtype": "success", "is_error": false, "duration_ms": 120000, "total_cost_usd": 0.25, "session_id": sid})
	}
	lines := make([]string, len(ev))
	for i, e := range ev {
		b, err := json.Marshal(e)
		if err != nil {
			panic(err) // the events are plain maps
		}
		lines[i] = string(b)
	}
	return strings.Join(lines, "\n")
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func review(lens, verdict, note string) string {
	return fmt.Sprintf("VERDICT: %s\n\n## %s review\n\n%s\n", verdict, strings.ToUpper(lens[:1])+lens[1:], note)
}

func requirements(title, intent string, reqs, decisions []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n## Intent\n\n%s\n\n## Requirements\n\n", title, intent)
	for i, r := range reqs {
		fmt.Fprintf(&b, "%d. %s\n", i+1, r)
	}
	b.WriteString("\n## Decisions\n\n")
	for _, d := range decisions {
		fmt.Fprintf(&b, "- %s\n", d)
	}
	return b.String()
}

func spec(criteria []string, tasks [][3]string, lenses string) string {
	var b strings.Builder
	b.WriteString("# Spec\n\n## Acceptance criteria\n\n")
	for i, c := range criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, c)
	}
	b.WriteString("\n## Tasks\n\n")
	var ids []string
	for _, t := range tasks {
		fmt.Fprintf(&b, "### %s %s\n\nSpecialist: %s\n\n", t[0], t[1], t[2])
		ids = append(ids, t[0])
	}
	fmt.Fprintf(&b, "Lenses: %s\n\n## Run\n\n%s\n", lenses, strings.Join(ids, ", "))
	return b.String()
}

func abs(jobDir, rel string) string { return filepath.Join(jobDir, rel) }

func since(j *job.Job, m float64, now time.Time) {
	t := now.Add(-time.Duration(m * float64(time.Minute)))
	j.WaitingSince = &t
}

func seeds(now time.Time) []seed {
	rateLimitDocs := map[string]string{
		"requirements": requirements("Rate limit the signup form",
			"Bots create thousands of accounts a day through `/signup`. Slow them down without hurting real people.",
			[]string{"At most 5 signups per IP per 10 minutes.", "A blocked request gets HTTP 429 and a friendly message.", "Limits are configurable per environment."},
			[]string{"Count per IP, not per session (answered in the grill).", "No CAPTCHA for now."}),
		"tech-discovery": "# Tech discovery\n\n## Findings\n\n- Signup lives in `src/routes/signup.ts`; there is no middleware layer yet.\n- Redis is already deployed (`REDIS_URL`) and used for sessions.\n\n| Option | Cost | Notes |\n| --- | --- | --- |\n| Redis `INCR` + `EXPIRE` | none | atomic, shared across pods |\n| In-memory map | none | breaks with more than one pod |\n\n## Risks\n\n- Behind the load balancer every request comes from one IP unless we trust `X-Forwarded-For`.\n",
		"design":         "# Design\n\n## Approach\n\nA small `rateLimit({ key, max, windowSec })` middleware backed by Redis, applied to `POST /signup`.\n\n```ts\napp.post('/signup', rateLimit({ key: clientIp, max: 5, windowSec: 600 }), signup)\n```\n\n## Alternatives\n\n- A reverse-proxy rule in nginx: faster, but invisible to the app and hard to test.\n\n## Questions for the human\n\nNone\n",
		"spec": spec([]string{"Six signups from one IP within 10 minutes: the sixth gets 429.", "The 429 page says when to try again.", "`RATE_LIMIT_SIGNUP` overrides the default of 5."},
			[][3]string{{"T1", "Rate limit middleware", "backend"}, {"T2", "Friendly 429 page", "frontend"}}, "product, security, code, ux, ui"),
		"test-plan": "# Test plan\n\n## Cases\n\n1. Sign up five times from one IP, then a sixth: expect 429 and the retry time.\n2. Wait out the window: signup works again.\n\nValidators: e2e, user\n",
	}
	steps := func(names ...string) []string { return names }
	discovery := steps("requirements", "tech-discovery", "design", "discovery-review", "planning")
	through := func(more ...string) []string { return append(slices.Clone(discovery), more...) }
	passed := []job.DiscoveryRecord{{N: 1, Verdict: "PASS"}}

	return []seed{
		{
			slug: "onboarding-checklist", feature: "Add an onboarding checklist to the account page", minutes: 6,
			mod: func(j *job.Job, _ string) {
				j.WaitingFor = job.WaitRequirements
				since(j, 4, now)
				j.Running = []string{"requirements"}
			},
			log: history(now, steps("requirements"), 6, 6, nil, [2]any{6.0, "start requirements (claude opus)"}),
		},
		{
			slug: "rate-limit", feature: "Rate limit the signup form", minutes: 190,
			mod: func(j *job.Job, _ string) {
				j.Stage, j.WaitingFor, j.Planned, j.Trip, j.Discovery = job.StageHumanReview, job.WaitHumanReview, true, 2, passed
				since(j, 26, now)
				j.PR, j.QAURL = pr(42), "https://qa-42.shop.acme.dev"
				j.Trips = []job.TripRecord{
					rec(1, 1, func(t *job.TripRecord) {
						t.Reviews, t.BuildJudge, t.Built = with(with(allPass, "security", "CHANGES"), "code", "CHANGES"), "CHANGES", []string{"T1", "T2"}
					}),
					rec(1, 2, func(t *job.TripRecord) {
						t.Reviews, t.BuildJudge, t.Validations, t.ValidationJudge, t.Built = allPass, "APPROVE", map[string]string{"e2e": "PASS", "user": "PASS"}, "PASS", []string{"T1"}
					}),
				}
			},
			docs: rateLimitDocs,
			files: map[string]string{
				"discovery-review-1.md": "VERDICT: PASS\n\nRequirements, findings and design agree. The proxy-IP risk is covered by the design.",
				"pr.md":                 "# Rate limit the signup form\n\nAdds a Redis-backed limiter to `POST /signup`.",
				"feedback-1.md":         "# Feedback 1 for rate-limit\n\n## Note\n\nPlease keep the 429 page short.",
			},
			trips: []map[string]string{
				{
					"build.md":           "STATUS: READY\n\n## T1 Rate limit middleware\n\nAdded `src/middleware/rateLimit.ts` and tests.\n\n## T2 Friendly 429 page\n\nAdded `views/429.html`.",
					"review-product.md":  review("product", "PASS", "Matches the requirements."),
					"review-security.md": review("security", "CHANGES", "1. `X-Forwarded-For` is trusted from any client: spoofable. Trust it only from the load balancer."),
					"review-code.md":     review("code", "CHANGES", "1. `windowSec` is read as a string from env; parse it."),
					"review-ux.md":       review("ux", "PASS", "The 429 page explains what happened and when to retry."),
					"review-ui.md":       review("ui", "PASS", "Uses the existing error page layout."),
					"build-judge.md":     "VERDICT: CHANGES\n\n## Fixes\n\n1. Trust `X-Forwarded-For` only from the load balancer (security).\n2. Parse `windowSec` as a number (code).",
				},
				{
					"build.md":            "STATUS: READY\n\n## Fixes\n\n- Proxy trust list from `TRUSTED_PROXIES`.\n- `windowSec` parsed with `Number()` and validated.",
					"review-product.md":   review("product", "PASS", "No further findings."),
					"review-security.md":  review("security", "PASS", "No further findings."),
					"review-code.md":      review("code", "PASS", "No further findings."),
					"review-ux.md":        review("ux", "PASS", "No further findings."),
					"review-ui.md":        review("ui", "PASS", "No further findings."),
					"build-judge.md":      "VERDICT: APPROVE\n\nBoth fixes landed with tests.",
					"rebase.md":           "STATUS: READY\n\nRebased onto origin/main without conflicts.",
					"validation-e2e.md":   "VERDICT: PASS\n\n| Case | Result |\n| --- | --- |\n| 1 | 429 after the fifth signup |\n| 2 | works again after 10 min |",
					"validation-user.md":  "VERDICT: PASS\n\nThe message is clear; the retry time is shown in local time.",
					"validation-judge.md": "VERDICT: PASS\n\nAll cases pass on the QA env.",
				},
			},
			logs: [][2]string{
				{"planner-1", claudeLog([]step{talk("Reading the requirements and the design."), tool("Read", "file_path", "docs/design-docs/rate-limit.md"), tool("Write", "file_path", "docs/specs/rate-limit.md"), talk("Spec written: 2 tasks, 5 lenses.")}, "ok")},
				{"builder-backend-2", claudeLog([]step{talk("Applying the judge fixes."), tool("Edit", "file_path", "src/middleware/rateLimit.ts"), tool("Bash", "command", "go test ./middleware"), talk("All 14 tests pass. Committed `fix: trust proxies explicitly`.")}, "ok")},
				{"validator-e2e-1", claudeLog([]step{talk("Opening https://qa-42.shop.acme.dev/signup"), tool("browser_navigate", "url", "https://qa-42.shop.acme.dev/signup"), tool("browser_click", "description", "Sign up"), talk(`Sixth signup returned 429 with "Try again at 14:20".`)}, "ok")},
			},
			log: history(now, through("build", "review", "build-judge", "planning", "build", "review", "build-judge", "test-planning", "rebase", "qa-wait", "validation", "validation-judge", "human-review"),
				190, 26, map[int]string{3: "PASS", 6: "CHANGES", 7: "CHANGES", 11: "APPROVE", 15: "PASS", 16: "PASS"},
				[2]any{150.0, "opened draft PR " + pr(42)}, [2]any{60.0, "QA env: https://qa-42.shop.acme.dev"}),
		},
		{
			slug: "signup-schema", feature: "Validate signup payloads on the server", minutes: 120,
			mod: func(j *job.Job, dir string) {
				j.Stage, j.WaitingFor, j.ResumeStage, j.Planned, j.Trip, j.Discovery = job.StageNeedsHuman, job.WaitEscalation, job.StageTestPlanning, true, 1, passed
				since(j, 12, now)
				j.PR = pr(45)
				j.QuestionsFile, j.ReasonFile = abs(dir, "trip-1/build-judge.md"), abs(dir, "trip-1/build-judge.md")
				j.Trips = []job.TripRecord{rec(1, 1, func(t *job.TripRecord) {
					t.Reviews, t.BuildJudge, t.Built = with(allPass, "code", "CHANGES"), "ESCALATE", []string{"T1", "T2"}
				})}
			},
			docs: map[string]string{
				"requirements": requirements("Validate signup payloads on the server", "Bad payloads reach the database today.", []string{"Reject unknown fields.", "Return field-level errors."}, []string{"Validation errors use the existing `{ errors: [] }` shape."}),
				"spec":         spec([]string{"A payload with an unknown field gets 400.", "Each invalid field is named in `errors`."}, [][3]string{{"T1", "Schema and middleware", "backend"}, {"T2", "Show field errors on the form", "frontend"}}, "product, security, code"),
			},
			trips: []map[string]string{{
				"build.md":           "STATUS: READY\n\n## T1 Schema and middleware\n\nAdded `zod` and `src/schemas/signup.ts`.",
				"review-product.md":  review("product", "PASS", "Covers both requirements."),
				"review-security.md": review("security", "PASS", "Unknown fields are stripped before the insert."),
				"review-code.md":     review("code", "CHANGES", "1. The builder added the dependency `zod` (12 kB gzipped). AGENTS.md says new dependencies need the owner's OK."),
				"build-judge.md":     "VERDICT: ESCALATE\n\nThe work is sound, but it adds a runtime dependency, which only the owner can approve.\n\n## Questions\n\n1. New dependency `zod` for schema validation: keep it, or hand-roll the checks?\n2. Should unknown fields be rejected or silently dropped?",
			}},
			logs: [][2]string{{"build-judge-1", claudeLog([]step{talk("Weighing 5 reviews against the spec."), tool("Read", "file_path", "trip-1/review-code.md"), talk("Escalating: new runtime dependency.")}, "ok")}},
			log:  history(now, through("build", "review", "build-judge", "needs-human"), 120, 12, map[int]string{3: "PASS", 6: "CHANGES", 7: "ESCALATE"}),
		},
		{
			slug: "csv-export", feature: "Export orders as CSV", minutes: 75,
			mod: func(j *job.Job, _ string) {
				j.Stage, j.WaitingFor, j.ResumeStage, j.Trip, j.Discovery = job.StageNeedsHuman, job.WaitFailure, job.StagePlanning, 1, passed
				since(j, 41, now)
				j.Reason = "planner wrote no file twice\n\nplanner-1.log, last lines:\n▸ Read docs/design-docs/csv-export.md\n✗ error_max_turns after 45s\nplanner-2.log, last lines:\n✗ Write docs/specs/csv-export.md: EACCES: permission denied\n✗ error_max_turns after 45s"
				j.Trips = []job.TripRecord{rec(1, 1, nil)}
			},
			docs: map[string]string{
				"requirements":   requirements("Export orders as CSV", "Support asks engineers for order exports every week.", []string{"Admins download orders for a date range as CSV.", "Columns match the finance template."}, []string{"UTF-8 with BOM, so Excel opens it."}),
				"tech-discovery": "# Tech discovery\n\n## Findings\n\n- Orders are paginated in `OrderRepo.list`; streaming is possible.\n\n## Risks\n\n- Large ranges may time out behind the 30 s proxy limit.",
				"design":         "# Design\n\n## Approach\n\nStream rows with `Readable.from`.\n\n## Alternatives\n\n- A background job that emails the file.\n\n## Questions for the human\n\nNone",
			},
			logs: [][2]string{
				{"planner-1", claudeLog([]step{talk("Reading the design."), tool("Read", "file_path", "docs/design-docs/csv-export.md")}, "max_turns")},
				{"planner-2", claudeLog([]step{talk("Retrying the plan."), toolErr("Write", "file_path", "docs/specs/csv-export.md", "EACCES: permission denied, open docs/specs/csv-export.md")}, "max_turns")},
			},
			log: history(now, through("needs-human"), 75, 41, map[int]string{3: "PASS", 4: "docs/specs/csv-export.md was not written"}),
		},
		{
			slug: "search-filters", feature: "Filter search results by price", minutes: 160,
			mod: func(j *job.Job, dir string) {
				j.Stage, j.WaitingFor, j.ResumeStage, j.CapHit, j.Planned, j.Trip, j.EnvRetries, j.Discovery = job.StageNeedsHuman, job.WaitEscalation, job.StageHumanReview, job.CapEnv, true, 1, 1, passed
				since(j, 8, now)
				j.PR, j.QAURL, j.ReasonFile = pr(47), "https://qa-47.shop.acme.dev", abs(dir, "trip-1/validation-judge.md")
				j.Trips = []job.TripRecord{rec(1, 1, func(t *job.TripRecord) {
					t.Reviews, t.BuildJudge, t.ValidationJudge, t.Built = allPass, "APPROVE", "ENV", []string{"T1"}
				})}
			},
			docs: map[string]string{"requirements": requirements("Filter search results by price", "Shoppers can't narrow big result pages.", []string{"A min/max price filter on search."}, []string{"Prices filter on the displayed currency."})},
			trips: []map[string]string{{
				"review-code.md":         review("code", "PASS", "Clean."),
				"build-judge.md":         "VERDICT: APPROVE",
				"validation-e2e.env1.md": "VERDICT: FAIL\n\nhttps://qa-47.shop.acme.dev answered 502 Bad Gateway.",
				"validation-judge.md":    "VERDICT: ENV\n\nThe QA env answered **502** twice. Nothing points at the change itself.",
			}},
			log: history(now, through("build", "review", "build-judge", "test-planning", "rebase", "qa-wait", "validation", "validation-judge", "needs-human"), 160, 8, map[int]string{3: "PASS", 7: "APPROVE", 12: "ENV"}),
		},
		{
			slug: "dark-mode", feature: "Dark mode for the storefront", minutes: 35,
			mod: func(j *job.Job, _ string) { j.Stage, j.Running = job.StageDesign, []string{"designer"} },
			docs: map[string]string{
				"requirements":   requirements("Dark mode for the storefront", "Night shoppers asked for it.", []string{"Follow the OS setting.", "A toggle in the footer overrides it."}, []string{"Product photos stay as they are."}),
				"tech-discovery": "# Tech discovery\n\n## Findings\n\n- Colors are hard-coded in 41 files. Theme tokens exist only in `checkout.css`.\n- A review once shipped this in a comment: <img src=x onerror=alert(1)> (it must show as text).\n\n```html\n<script>document.body.classList.add('dark')</script>\n```\n\n## Risks\n\n- [Old prototype](javascript:alert(1)) used inline styles; see [the issue](https://github.com/acme/shop/issues/311).\n- Token names need sign-off from design@acme.dev or <brand@acme.dev>.\n",
			},
			logs: [][2]string{
				{"tech-discoverer-1", claudeLog([]step{tool("Grep", "pattern", "#[0-9a-f]{6}"), talk("Found 41 files with hard-coded colors.")}, "ok")},
				{"designer-1", claudeLog([]step{talk("Drafting a token-based approach."), tool("Read", "file_path", "src/styles/checkout.css")}, "")},
			},
			log: history(now, steps("requirements", "tech-discovery", "design"), 35, 3, nil, [2]any{2.9, "start designer (claude opus)"}),
		},
		{
			slug: "gift-cards", feature: "Escape HTML in product reviews (<script> tags show as text)", minutes: 14,
			mod:  func(j *job.Job, _ string) { j.Stage, j.Running = job.StageTechDiscovery, []string{"tech-discoverer"} },
			docs: map[string]string{"requirements": requirements("Escape HTML in product reviews", "A review with `<script>` broke the product page.", []string{"Review text renders as text."}, []string{"Existing reviews are escaped on read, not migrated."})},
			logs: [][2]string{{"tech-discoverer-1", claudeLog([]step{tool("Grep", "pattern", "dangerouslySetInnerHTML")}, "")}},
			log:  history(now, steps("requirements", "tech-discovery"), 14, 2, nil, [2]any{1.9, "start tech-discoverer (claude sonnet)"}),
		},
		{
			slug: "order-history", feature: "Paginate the order history page", minutes: 95,
			mod: func(j *job.Job, _ string) {
				j.Stage, j.Planned, j.Trip, j.Discovery, j.PR, j.Running = job.StageReview, true, 1, passed, pr(44), []string{"reviewer-ux", "reviewer-ui"}
				j.Trips = []job.TripRecord{rec(1, 1, func(t *job.TripRecord) {
					t.Reviews, t.Built = map[string]string{"product": "PASS", "security": "PASS", "code": "CHANGES", "ux": "pending", "ui": "pending"}, []string{"T1", "T2", "T3"}
				})}
			},
			docs: map[string]string{
				"requirements": requirements("Paginate the order history page", "Customers with 500+ orders wait 9 s for the page.", []string{"20 orders per page.", "Keep the filter when paging."}, []string{"Cursor pagination, not offsets."}),
			},
			trips: []map[string]string{{
				"build.md":           "STATUS: READY\n\n## T1 Cursor query\n\n## T2 API params\n\n## T3 Pager component",
				"review-product.md":  review("product", "PASS", "Both criteria are met."),
				"review-security.md": review("security", "PASS", "The cursor is signed."),
				"review-code.md":     review("code", "CHANGES", "1. `decodeCursor` throws on bad input; return 400 instead of 500."),
			}},
			logs: [][2]string{
				{"builder-data-1", claudeLog([]step{tool("Edit", "file_path", "src/db/orders.ts"), tool("Bash", "command", "go test ./db")}, "ok")},
				{"reviewer-code-1", claudeLog([]step{tool("Bash", "command", "git diff origin/main...HEAD --stat"), talk("One finding: decodeCursor throws.")}, "ok")},
				{"reviewer-ui-1", claudeLog([]step{talk("Opening http://localhost:5130/orders"), tool("browser_navigate", "url", "http://localhost:5130/orders")}, "")},
				{"reviewer-ux-1", claudeLog([]step{talk("Checking keyboard paging."), tool("browser_press_key", "key", "Tab")}, "")},
			},
			log: history(now, through("build", "review"), 95, 5, map[int]string{3: "PASS"}, [2]any{3.0, "reviewer-product: PASS"}, [2]any{2.0, "reviewer-security: PASS"}, [2]any{1.0, "reviewer-code: CHANGES"}),
		},
		{
			slug: "promo-codes", feature: "Apply promo codes at checkout", minutes: 230,
			mod: func(j *job.Job, _ string) {
				j.Stage, j.Planned, j.Trip, j.Discovery, j.PR, j.QAURL, j.Running = job.StageValidation, true, 2, passed, pr(43), "https://qa-43.shop.acme.dev", []string{"validator-user"}
				j.Trips = []job.TripRecord{
					rec(1, 1, func(t *job.TripRecord) { t.Reviews, t.BuildJudge = with(allPass, "product", "CHANGES"), "CHANGES" }),
					rec(1, 2, func(t *job.TripRecord) {
						t.Reviews, t.BuildJudge, t.Validations = allPass, "APPROVE", map[string]string{"e2e": "PASS", "user": "pending"}
					}),
				}
			},
			docs: map[string]string{"requirements": requirements("Apply promo codes at checkout", "Marketing runs campaigns by hand.", []string{"One code per order.", "Show the discount before payment."}, []string{"Codes are case-insensitive."})},
			trips: []map[string]string{
				{"review-product.md": review("product", "CHANGES", "1. Expired codes show no message."), "build-judge.md": "VERDICT: CHANGES\n\n1. Message for expired codes."},
				{"build-judge.md": "VERDICT: APPROVE", "validation-e2e.md": "VERDICT: PASS\n\nAll 4 cases pass."},
			},
			logs: [][2]string{
				{"validator-e2e-1", claudeLog([]step{tool("browser_navigate", "url", "https://qa-43.shop.acme.dev/cart"), talk("All 4 cases pass.")}, "ok")},
				{"validator-user-1", claudeLog([]step{talk("Trying the checkout as a first-time shopper."), tool("browser_type", "text", "WINTER10")}, "")},
			},
			log: history(now, through("build", "review", "build-judge", "planning", "build", "review", "build-judge", "test-planning", "rebase", "qa-wait", "validation"), 230, 6, map[int]string{3: "PASS", 7: "CHANGES", 11: "APPROVE"}, [2]any{5.5, "validator-e2e: PASS"}),
		},
		{
			slug: "sitemap", feature: "Generate a sitemap for search engines", minutes: 140,
			mod: func(j *job.Job, _ string) {
				ready := true
				j.Stage, j.Planned, j.Trip, j.Discovery, j.PR, j.Ready, j.Running = job.StageFinalize, true, 1, passed, pr(41), &ready, []string{"summarizer"}
				j.Trips = []job.TripRecord{rec(1, 1, func(t *job.TripRecord) {
					t.Reviews, t.BuildJudge, t.Validations, t.ValidationJudge = allPass, "APPROVE", map[string]string{"e2e": "PASS"}, "PASS"
				})}
			},
			logs: [][2]string{{"summarizer-1", claudeLog([]step{talk("Writing the PR body.")}, "")}},
			log:  history(now, through("build", "review", "build-judge", "test-planning", "rebase", "qa-wait", "validation", "validation-judge", "human-review", "finalize"), 140, 1, map[int]string{3: "PASS", 7: "APPROVE", 12: "PASS"}, [2]any{1.5, "approve: human-review → finalize"}),
		},
		{
			slug: "password-reset", feature: "Password reset by email", minutes: 60 * 26,
			mod: func(j *job.Job, _ string) {
				ready := true
				j.Stage, j.Planned, j.Trip, j.Discovery, j.PR, j.Ready = job.StageDone, true, 1, passed, pr(38), &ready
			},
			log: history(now, through("build", "review", "build-judge", "test-planning", "rebase", "qa-wait", "validation", "validation-judge", "human-review", "finalize", "done"), 60*26, 60*20, map[int]string{3: "PASS", 7: "APPROVE", 12: "PASS"}),
		},
		{
			slug: "image-cdn", feature: "Serve product images from the CDN", minutes: 60 * 50,
			mod: func(j *job.Job, _ string) {
				ready := false
				j.Stage, j.Planned, j.Trip, j.Discovery, j.PR, j.Ready = job.StageDone, true, 3, passed, pr(36), &ready
			},
			log: history(now, steps("build-judge", "needs-human", "finalize", "done"), 60*50, 60*47, nil, [2]any{60.0 * 48, "approve: needs-human → finalize"}),
		},
		{
			slug: "graphql-cart", feature: "Rewrite the cart on GraphQL", minutes: 60 * 30,
			mod: func(j *job.Job, _ string) { j.Stage, j.PR = job.StageDiscarded, pr(39) },
			log: history(now, steps("requirements", "tech-discovery", "discarded"), 60*30, 60*29, nil, [2]any{60.0 * 29, "discard: tech-discovery → discarded"}),
		},
	}
}
