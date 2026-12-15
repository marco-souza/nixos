package dashboard

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

const (
	port     = 5110
	wantCSP  = "default-src 'self'; img-src 'self' data:"
	someHost = "localhost:5110"
	jobID    = "reviewme"
)

type noSpawner struct{}

func (noSpawner) Start(context.Context, proc.SpawnRequest) error { return nil }
func (noSpawner) IsAlive(string, string) bool                    { return false }
func (noSpawner) Kill(string, string)                            {}
func (noSpawner) KillAgents(string)                              {}
func (noSpawner) RespawnDriver(string, string, string) error     { return nil }
func (noSpawner) Detach([]string, string, string) error          { return nil }

type okRunner struct{}

func (okRunner) Run(context.Context, []string, proc.Opts) (proc.Result, error) {
	return proc.Result{}, nil
}

// fixture is a repo with one job waiting for review, and its handler.
type fixture struct {
	repo    string
	jobDir  string
	handler http.Handler
	clock   *testkit.FakeClock
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	repo := t.TempDir()
	now := time.Now()
	j := job.New(job.NewArgs{ID: jobID, Branch: "feature/" + jobID, Base: "main", Feature: "Review me", Repo: repo, Slot: 1, Now: now})
	j.Stage, j.WaitingFor = job.StageHumanReview, job.WaitHumanReview
	p := job.NewPaths(repo, jobID)
	if err := job.Save(p.JobFile, &j, now); err != nil {
		t.Fatal(err)
	}
	var ex proc.Runner = okRunner{}
	clock := testkit.NewFakeClock()
	d := deps.Deps{
		Exec: ex, Spawner: noSpawner{}, Now: clock.Now, Log: func(string) {},
		Git: &git.Git{Exec: ex, Repo: repo}, GH: &git.GitHub{Exec: ex, Repo: repo},
	}
	return fixture{repo: repo, jobDir: p.JobDir, handler: New(repo, port, d).Handler(), clock: clock}
}

func (f fixture) do(t *testing.T, method, target string, mod func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Host = someHost
	if method == http.MethodPost {
		req.Header.Set("X-Factory", "1")
	}
	if mod != nil {
		mod(req)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f fixture) writeDoc(t *testing.T, rel, body string) {
	t.Helper()
	file := filepath.Join(f.jobDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostGuard(t *testing.T) {
	f := newFixture(t)
	for host, want := range map[string]int{
		"localhost:5110": 200, "127.0.0.1:5110": 200,
		"localhost:9999": 403, "evil.example:5110": 403, "localhost": 403, "": 403,
	} {
		rec := f.do(t, http.MethodGet, "/", func(r *http.Request) { r.Host = host })
		if rec.Code != want {
			t.Errorf("Host %q: got %d, want %d", host, rec.Code, want)
		}
	}
}

func TestPostGuards(t *testing.T) {
	f := newFixture(t)
	for name, tc := range map[string]struct {
		mod  func(*http.Request)
		want int
	}{
		"foreign origin":         {func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, 403},
		"origin of another port": {func(r *http.Request) { r.Header.Set("Origin", "http://localhost:9999") }, 403},
		"no X-Factory":           {func(r *http.Request) { r.Header.Del("X-Factory") }, 403},
		"X-Factory not 1":        {func(r *http.Request) { r.Header.Set("X-Factory", "0") }, 403},
		"own origin":             {func(r *http.Request) { r.Header.Set("Origin", "http://localhost:5110") }, 200},
		"no origin":              {nil, 200},
	} {
		// Discard is the one action that needs no driver lock; use feedback, which only needs a note.
		rec := f.do(t, http.MethodPost, "/jobs/"+jobID+"/feedback?note=x", func(r *http.Request) {
			r.Form = url.Values{"note": {"please change it"}}
			if tc.mod != nil {
				tc.mod(r)
			}
		})
		if rec.Code != tc.want {
			t.Errorf("%s: got %d (%s), want %d", name, rec.Code, strings.TrimSpace(rec.Body.String()), tc.want)
		}
		if tc.want == 200 {
			// The first success moved the job on; reset it for the next case.
			f = newFixture(t)
		}
	}
}

func TestDocPathsStayInTheJobFolder(t *testing.T) {
	f := newFixture(t)
	f.writeDoc(t, "docs/design.md", "# Design\n")
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.jobDir, "leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(f.jobDir, "leakdir")); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"doc", "file"} {
		for path, want := range map[string]int{
			"docs/design.md":      200,
			"docs/missing.md":     404,
			"../job.json":         403,
			"../../../etc/passwd": 403,
			"/etc/passwd":         403,
			"leak.md":             403,
			"leakdir/secret.md":   403,
			"":                    403,
			"docs":                404,
		} {
			rec := f.do(t, http.MethodGet, "/jobs/"+jobID+"/"+route+"?path="+url.QueryEscape(path), nil)
			if rec.Code != want {
				t.Errorf("%s %q: got %d, want %d", route, path, rec.Code, want)
			}
		}
	}
}

func TestMarkdownIsSafe(t *testing.T) {
	f := newFixture(t)
	f.writeDoc(t, "docs/design.md", "# Design\n\n<script>alert(1)</script>\n\n[bad](javascript:alert(1)) and [ok](https://example.com) and [far](//evil.example/x)\n\n<img src=x onerror=alert(1)>\n\n<javascript:alert(2)>\n\na <b onclick=alert(1)>tag</b> mid-line\n\n![shot](proof/a.png) [rel](../x.md)\n\n[enc](/&#x2F;evil.example/x) [dec](/&#47;evil.example/x) [named](/&sol;evil.example/x) [refd][r]\n\n[r]: /&#x2F;evil.example/x\n\nsee https://github.com/o/r/pull/1 here and <https://example.com/x>\n\nwrite a@b.co or <c@d.co> or [mail](mailto:e@f.co), not [nomail](mailto:)\n")
	body := f.do(t, http.MethodGet, "/jobs/"+jobID+"/doc?path=docs/design.md", nil).Body.String()
	for _, bad := range []string{"<script", "<img src=x", "<b onclick", "raw HTML omitted", `href=""`, `href="javascript`, `href="//`} {
		if strings.Contains(body, bad) {
			t.Errorf("rendered doc contains %q:\n%s", bad, body)
		}
	}
	for _, want := range []string{
		"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;img src=x onerror=alert(1)&gt;", "&lt;b onclick=alert(1)&gt;",
		"bad", "far", "enc", "dec", "named", "refd", "nomail", `/jobs/` + jobID + `/file?path=docs%2Fproof%2Fa.png`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered doc lacks %q:\n%s", want, body)
		}
	}
	for _, label := range []string{"bad", "far", "javascript:alert(2)", "enc", "dec", "named", "refd", "nomail"} {
		if regexp.MustCompile(`<a [^>]*>` + regexp.QuoteMeta(label) + `</a>`).MatchString(body) {
			t.Errorf("%q is still inside an <a>:\n%s", label, body)
		}
	}
	for _, want := range []string{
		`href="https://example.com" target="_blank" rel="noopener noreferrer"`,
		`<a href="/jobs/` + jobID + `/file?path=x.md" target="_blank" rel="noopener noreferrer">rel</a>`,
		`<a href="https://github.com/o/r/pull/1" target="_blank" rel="noopener noreferrer">`,
		`<a href="https://example.com/x" target="_blank" rel="noopener noreferrer">`,
		`<a href="mailto:a@b.co" target="_blank" rel="noopener noreferrer">a@b.co</a>`,
		`<a href="mailto:c@d.co" target="_blank" rel="noopener noreferrer">c@d.co</a>`,
		`<a href="mailto:e@f.co" target="_blank" rel="noopener noreferrer">mail</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered doc lacks %q:\n%s", want, body)
		}
	}
}

func TestActionsRefuseWhileADriverRuns(t *testing.T) {
	f := newFixture(t)
	// This process is alive, so its pid in the lock is a live driver.
	f.writeDoc(t, "driver.lock", strconv.Itoa(os.Getpid())+"\n")
	for _, action := range []string{"approve", "retry"} {
		rec := f.do(t, http.MethodPost, "/jobs/"+jobID+"/"+action, nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "driver already running") {
			t.Errorf("%s: got %d %q, want 409 with the lock message", action, rec.Code, rec.Body.String())
		}
	}
}

func TestApproveAnswersWithTheBoard(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, http.MethodPost, "/jobs/"+jobID+"/approve", nil)
	if rec.Code != 200 || rec.Header().Get("HX-Retarget") != "#board" {
		t.Fatalf("got %d, HX-Retarget %q", rec.Code, rec.Header().Get("HX-Retarget"))
	}
	if !strings.Contains(rec.Body.String(), `id="board"`) {
		t.Errorf("no board in the answer:\n%s", rec.Body.String())
	}
	// Approving a job that no longer waits is refused with the message.
	again := f.do(t, http.MethodPost, "/jobs/"+jobID+"/approve", nil)
	if again.Code != http.StatusBadRequest || !strings.Contains(again.Body.String(), "nothing to approve") {
		t.Errorf("second approve: got %d %q", again.Code, again.Body.String())
	}
}

func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		method, target string
		mod            func(*http.Request)
	}{
		{http.MethodGet, "/", nil},
		{http.MethodGet, "/board", nil},
		{http.MethodGet, "/jobs/" + jobID + "?tab=timeline", nil},
		{http.MethodGet, "/jobs/nope", nil},
		{http.MethodGet, "/jobs/" + jobID + "/doc?path=../job.json", nil},
		{http.MethodGet, "/static/app.js", nil},
		{http.MethodGet, "/static/missing.js", nil},
		{http.MethodGet, "/nowhere", nil},
		{http.MethodGet, "/", func(r *http.Request) { r.Host = "evil.example" }},
		{http.MethodPost, "/jobs/" + jobID + "/approve", func(r *http.Request) { r.Header.Del("X-Factory") }},
	} {
		rec := f.do(t, tc.method, tc.target, tc.mod)
		if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s %s (%d): CSP %q", tc.method, tc.target, rec.Code, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s (%d): Cache-Control %q", tc.method, tc.target, rec.Code, got)
		}
	}
}

func TestPageConfiguresHTMXForTheCSP(t *testing.T) {
	f := newFixture(t)
	body := f.do(t, http.MethodGet, "/", nil).Body.String()
	for _, want := range []string{`"includeIndicatorStyles":false`, `"allowEval":false`, `hx-headers='{"X-Factory":"1"}'`, "Needs you", "Review me"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "<style") || strings.Contains(body, ` style="`) || strings.Contains(body, " onclick=") {
		t.Error("page has inline style or script handlers, which the CSP blocks")
	}
}

func TestLogo(t *testing.T) {
	f := newFixture(t)
	body := f.do(t, http.MethodGet, "/", nil).Body.String()
	for _, want := range []string{`<link rel="icon" href="/static/logo.svg" type="image/svg+xml">`, `<img src="/static/logo.svg"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	rec := f.do(t, http.MethodGet, "/static/logo.svg", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Body.String(), "<svg") {
		t.Errorf("logo: got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestDrawerTabsAndMissingJob(t *testing.T) {
	f := newFixture(t)
	f.writeDoc(t, "docs/spec.md", "# Spec\n")
	f.writeDoc(t, "trip-1/build.md", "STATUS: READY\n")
	f.writeDoc(t, "logs/builder-1.log", "plain line\n")
	f.writeDoc(t, "activity.log", "10:00:00 build → review\n")
	for tab, want := range map[string]string{
		"timeline": "build → review", "docs": "not yet", "trips": "build", "logs": "builder-1",
	} {
		rec := f.do(t, http.MethodGet, "/jobs/"+jobID+"?tab="+tab, nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("tab %s: %d, lacks %q", tab, rec.Code, want)
		}
	}
	if rec := f.do(t, http.MethodGet, "/jobs/gone", nil); rec.Code != 404 || !strings.Contains(rec.Body.String(), "Job not found") {
		t.Errorf("missing job: %d %q", rec.Code, rec.Body.String())
	}
	if rec := f.do(t, http.MethodGet, "/jobs/"+jobID+"/log?name=../job", nil); rec.Code != 404 {
		t.Errorf("log outside the logs folder: got %d", rec.Code)
	}
	f.writeDoc(t, "../secret.log", "top secret\n")
	if rec := f.do(t, http.MethodGet, "/jobs/"+jobID+"?tab=logs&pick=../../secret", nil); strings.Contains(rec.Body.String(), "top secret") {
		t.Error("the logs tab read a file outside the logs folder")
	}
	if rec := f.do(t, http.MethodGet, "/jobs/"+jobID+"/log?name=builder-1", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "plain line") {
		t.Errorf("log: %d %q", rec.Code, rec.Body.String())
	}
}

// save rewrites the fixture's job.
func (f fixture) save(t *testing.T, mod func(*job.Job)) {
	t.Helper()
	p := job.NewPaths(f.repo, jobID)
	j, err := job.Load(p.JobFile)
	if err != nil {
		t.Fatal(err)
	}
	mod(&j)
	if err := job.Save(p.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestBoardChips(t *testing.T) {
	f := newFixture(t)
	board := func() string { return f.do(t, http.MethodGet, "/board", nil).Body.String() }
	// A review in progress: lenses in order, then the judge, pending while its stage runs.
	f.save(t, func(j *job.Job) {
		j.Stage, j.WaitingFor, j.Trip = job.StageBuildJudge, "", 1
		j.Trips = []job.TripRecord{{Cycle: 1, Trip: 1, Reviews: map[string]string{"code": "CHANGES", "product": "PASS", "security": "ESCALATE"}}}
	})
	got := board()
	for _, want := range []string{
		`class="badge badge-sm badge-soft badge-success" title="product: PASS">prod ✓`,
		`class="badge badge-sm badge-soft badge-error" title="security: ESCALATE">sec !`,
		`class="badge badge-sm badge-soft badge-warning" title="code: CHANGES">code ✗`,
		`class="badge badge-sm badge-dash font-bold" title="judge: pending">judge …`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("review chips lack %q", want)
		}
	}
	if strings.Index(got, "prod ✓") > strings.Index(got, "sec !") || strings.Index(got, "sec !") > strings.Index(got, "code ✗") || strings.Index(got, "code ✗") > strings.Index(got, "judge …") {
		t.Error("chips are not in lens order, judge last")
	}
	// Once validation has started its row replaces the review row.
	f.save(t, func(j *job.Job) {
		j.Stage = job.StageValidation
		j.Trips[0].Validations = map[string]string{"user": "PASS", "capacity": "FAIL", "e2e": "pending"}
	})
	got = board()
	for _, want := range []string{
		`class="badge badge-sm badge-soft badge-error" title="capacity: FAIL">cap ✗`,
		`class="badge badge-sm badge-dash" title="e2e: pending">e2e …`,
		`class="badge badge-sm badge-soft badge-success" title="user: PASS">user ✓`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("validation chips lack %q", want)
		}
	}
	if strings.Contains(got, "prod ✓") || strings.Index(got, "e2e …") > strings.Index(got, "user ✓") || strings.Index(got, "user ✓") > strings.Index(got, "cap ✗") {
		t.Error("validation row is not alone and in validator order")
	}
	// An unknown verdict is a ghost badge, and the judge's is bold.
	f.save(t, func(j *job.Job) { j.Trips[0].ValidationJudge = "MAYBE" })
	if got = board(); !strings.Contains(got, `class="badge badge-sm badge-soft badge-ghost font-bold" title="judge: MAYBE">judge ?`) {
		t.Error("an unknown verdict is not a bold ghost badge")
	}
	// Finished jobs show none.
	f.save(t, func(j *job.Job) { j.Stage = job.StageDone })
	if got = board(); strings.Contains(got, ` verdicts"`) {
		t.Error("a done job shows chips")
	}
	f.save(t, func(j *job.Job) { j.Stage = job.StageDiscarded })
	if got = f.do(t, http.MethodGet, "/board", nil).Body.String(); strings.Contains(got, ` verdicts"`) {
		t.Error("a discarded job shows chips")
	}
}

var laneTag = regexp.MustCompile(`<section class="([^"]*)" data-lane="([a-z]+)"`)

// lanesOf is the board's lanes in order: key, classes and the markup up to the next lane.
func lanesOf(t *testing.T, body string) (keys []string, class, inner map[string]string) {
	t.Helper()
	class, inner = map[string]string{}, map[string]string{}
	at := laneTag.FindAllStringSubmatchIndex(body, -1)
	for i, m := range at {
		end := len(body)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		k := body[m[4]:m[5]]
		keys = append(keys, k)
		class[k], inner[k] = body[m[2]:m[3]], body[m[0]:end]
	}
	return keys, class, inner
}

func shut(class string) bool { return slices.Contains(strings.Fields(class), "shut") }

func TestBoardLanes(t *testing.T) {
	f := newFixture(t)
	board := func(cookie string) string {
		return f.do(t, http.MethodGet, "/board", func(r *http.Request) {
			if cookie != "" {
				r.Header.Set("Cookie", "lane="+cookie)
			}
		}).Body.String()
	}
	// The review waits on the human: the needs lane holds its ticket; every other lane is a shut pill.
	keys, class, inner := lanesOf(t, board(""))
	// Discarded to the left of needs, the pipeline and done to its right.
	if want := []string{"discarded", "needs", "discovery", "building", "validation", "deploy", "done"}; !slices.Equal(keys, want) {
		t.Fatalf("lanes %v, want %v", keys, want)
	}
	pills := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == "needs" })
	if shut(class["needs"]) || !strings.Contains(inner["needs"], `id="t-`+jobID+`"`) {
		t.Errorf("needs lane: class %q, want it open with the ticket", class["needs"])
	}
	for _, k := range pills {
		if !shut(class[k]) {
			t.Errorf("lane %s is open with no lane cookie", k)
		}
	}
	// A running job sits in its shut lane, its step on the card's tab.
	f.save(t, func(j *job.Job) { j.Stage, j.WaitingFor = job.StageReview, "" })
	_, class, inner = lanesOf(t, board(""))
	if shut(class["needs"]) || !shut(class["building"]) {
		t.Errorf("needs %q, building %q: want needs open, building shut", class["needs"], class["building"])
	}
	if !regexp.MustCompile(`id="c-`+jobID+`"[\s\S]*?class="fcard-step">review<`).MatchString(inner["building"]) || !strings.Contains(inner["building"], "Started") {
		t.Errorf("building lane lacks the card with its step tab and start time:\n%s", inner["building"])
	}
	// A pill's color grows with its cards: one job in Building, none in Deploy.
	if !strings.Contains(inner["building"], `data-lane="building" data-fill="1"`) || !strings.Contains(inner["deploy"], `data-lane="deploy" data-fill="0"`) {
		t.Errorf("pills don't carry their fill:\n%s\n%s", inner["building"][:200], inner["deploy"][:200])
	}
	// The lane cookie opens one lane, and only that one.
	_, class, inner = lanesOf(t, board("building"))
	for _, k := range pills {
		if shut(class[k]) != (k != "building") {
			t.Errorf("lane=building: %s is %q", k, class[k])
		}
	}
	if !strings.Contains(inner["building"], `aria-expanded="true"`) || !strings.Contains(inner["deploy"], `aria-expanded="false"`) {
		t.Error("the lane heads' aria-expanded don't follow the lanes")
	}
	_, class, inner = lanesOf(t, board("deploy"))
	if shut(class["deploy"]) || !strings.Contains(inner["deploy"], "Nothing being shipped") {
		t.Errorf("an open empty lane: class %q, want its empty line", class["deploy"])
	}
	// The needs lane is never shut and has no toggle; the new-job card tops it.
	for _, cookie := range []string{"needs", "junk"} {
		_, class, inner = lanesOf(t, board(cookie))
		if shut(class["needs"]) || strings.Contains(inner["needs"], "data-lane-toggle") || !shut(class["building"]) {
			t.Errorf("lane=%s: needs %q (toggle %v), building %q", cookie, class["needs"], strings.Contains(inner["needs"], "data-lane-toggle"), class["building"])
		}
	}
	if card, ticket := strings.Index(inner["needs"], `data-dialog="new-dialog"`), strings.Index(inner["needs"], "Nothing needs you"); card < 0 || card > ticket {
		t.Errorf("the new-job card is not on top of the needs lane:\n%s", inner["needs"])
	}
	if strings.Contains(inner["needs"], "<textarea") {
		t.Error("the needs lane has a text box: it belongs in the new-job dialog")
	}
	// A discarded job is in the discarded lane, which opens like the others; done has no toggle for it.
	f.save(t, func(j *job.Job) { j.Stage = job.StageDiscarded })
	_, class, inner = lanesOf(t, board("discarded"))
	if shut(class["discarded"]) || !shut(class["building"]) || !strings.Contains(inner["discarded"], `id="c-`+jobID+`"`) || !strings.Contains(inner["discarded"], `data-fill="1"`) {
		t.Errorf("lane=discarded: class %q, building %q:\n%s", class["discarded"], class["building"], inner["discarded"])
	}
	if strings.Contains(inner["done"], `id="c-`+jobID+`"`) || strings.Contains(inner["done"], "Show discarded") {
		t.Errorf("done lane still holds discarded work:\n%s", inner["done"])
	}
	if page := f.do(t, http.MethodGet, "/", nil).Body.String(); !regexp.MustCompile(`<dialog id="new-dialog"[\s\S]*hx-post="/jobs"[\s\S]*id="new-feature"`).MatchString(page) {
		t.Error("the page has no new-job dialog posting to /jobs")
	}
}

func TestFillOf(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 1, 7: 7, maxFill: maxFill, maxFill + 1: maxFill, 99: maxFill} {
		if got := fillOf(n); got != want {
			t.Errorf("fillOf(%d) = %d, want %d", n, got, want)
		}
	}
}

// spySpawner records what the page sent to the background.
type spySpawner struct {
	noSpawner
	detached *[][]string
}

func (s spySpawner) Detach(argv []string, _, logFile string) error {
	*s.detached = append(*s.detached, append(slices.Clone(argv), logFile))
	return nil
}

func TestNewJob(t *testing.T) {
	f := newFixture(t)
	var detached [][]string
	ex := okRunner{}
	d := deps.Deps{
		Exec: ex, Spawner: spySpawner{detached: &detached}, Now: f.clock.Now, Log: func(string) {}, Self: "/bin/factory",
		Git: &git.Git{Exec: ex, Repo: f.repo}, GH: &git.GitHub{Exec: ex, Repo: f.repo},
	}
	f.handler = New(f.repo, port, d).Handler()
	start := func(feature string) *httptest.ResponseRecorder {
		return f.do(t, http.MethodPost, "/jobs", func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(url.Values{"feature": {feature}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		})
	}
	needs := func(body string) string {
		_, _, inner := lanesOf(t, body)
		return inner["needs"]
	}
	if rec := start("  "); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "say what to build") {
		t.Errorf("no feature: got %d %q", rec.Code, rec.Body.String())
	}
	// It runs `factory new` in the background and answers with the board, which shows it starting.
	rec := start(" Add dark mode ")
	if rec.Code != 200 || rec.Header().Get("HX-Retarget") != "#board" {
		t.Fatalf("start: got %d, HX-Retarget %q: %s", rec.Code, rec.Header().Get("HX-Retarget"), rec.Body.String())
	}
	if len(detached) != 1 {
		t.Fatalf("detached %v, want one call", detached)
	}
	argv, logFile := detached[0][:len(detached[0])-1], detached[0][len(detached[0])-1]
	if want := []string{"/bin/factory", "new", "--repo", f.repo, "--", "Add dark mode"}; !slices.Equal(argv, want) {
		t.Errorf("argv %q, want %q", argv, want)
	}
	if !strings.HasPrefix(logFile, filepath.Join(f.repo, ".factory", "new")+string(filepath.Separator)) {
		t.Errorf("log %q is not under .factory/new", logFile)
	}
	if got := needs(rec.Body.String()); !strings.Contains(got, "Add dark mode") || !strings.Contains(got, "Starting") {
		t.Errorf("no starting card:\n%s", got)
	}
	write := func(file, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Its progress is the last line of its log.
	write(logFile, "✓ base main\n\x1b[32m✓\x1b[0m job dark-mode on feature/dark-mode\n")
	if got := needs(f.do(t, http.MethodGet, "/board", nil).Body.String()); !strings.Contains(got, "✓ job dark-mode on feature/dark-mode") {
		t.Errorf("no progress line:\n%s", got)
	}
	// Once its job is on the board, the starting card is gone.
	j := job.New(job.NewArgs{ID: "dark-mode", Branch: "feature/dark-mode", Base: "main", Feature: "Add dark mode", Repo: f.repo, Slot: 2, Now: f.clock.Now()})
	if err := job.Save(job.NewPaths(f.repo, "dark-mode").JobFile, &j, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := needs(f.do(t, http.MethodGet, "/board", nil).Body.String()); strings.Contains(got, "Starting") || !strings.Contains(got, `id="t-dark-mode"`) {
		t.Errorf("want the job's ticket, not the starting card:\n%s", got)
	}
	// A start that failed shows why until it is dismissed.
	start("Break things")
	write(detached[1][len(detached[1])-1], "✓ base main\nfactory: gh: not logged in\n")
	got := needs(f.do(t, http.MethodGet, "/board", nil).Body.String())
	m := regexp.MustCompile(`hx-post="(/starts/\d+/dismiss)"`).FindStringSubmatch(got)
	if !strings.Contains(got, "Could not start") || !strings.Contains(got, "gh: not logged in") || m == nil {
		t.Fatalf("no failed card with a dismiss button:\n%s", got)
	}
	if rec := f.do(t, http.MethodPost, m[1], nil); rec.Code != 200 || strings.Contains(needs(rec.Body.String()), "Break things") {
		t.Errorf("dismiss: got %d, card still there: %v", rec.Code, strings.Contains(rec.Body.String(), "Break things"))
	}
}

func TestCardStamp(t *testing.T) {
	f := newFixture(t)
	board := func() string { return f.do(t, http.MethodGet, "/board", nil).Body.String() }
	f.save(t, func(j *job.Job) { j.Stage, j.WaitingFor, j.Trip = job.StagePlanning, "", 2 })
	// The factory's last move, with the verdict that made it.
	f.writeDoc(t, "activity.log", "14:02:33 review → build-judge (code CHANGES; product PASS)\n14:05:10 build-judge → planning (CHANGES)\n14:05:11 start planner (claude, opus)\n")
	if got := board(); !strings.Contains(got, `<p class="stamp" title="judge → plan · CHANGES at 14:05:10">judge → plan · CHANGES · 14:05</p>`) {
		t.Errorf("no factory stamp:\n%s", got)
	}
	// A human command is yours.
	f.writeDoc(t, "activity.log", "14:05:10 build-judge → needs-human (trip cap (2) reached)\n14:07:00 retry: needs-human → planning\n")
	if got := board(); !strings.Contains(got, `<p class="stamp stamp-you" title="you retried at 14:07:00">you retried · 14:07</p>`) {
		t.Errorf("no stamp of yours:\n%s", got)
	}
	// A ticket has none.
	f.save(t, func(j *job.Job) { j.Stage, j.WaitingFor = job.StageHumanReview, job.WaitHumanReview })
	if got := board(); strings.Contains(got, `class="stamp`) {
		t.Error("a ticket shows a stamp")
	}
}

func TestDiscardConfirm(t *testing.T) {
	f := newFixture(t)
	confirm := func() string {
		body := f.do(t, http.MethodGet, "/board", nil).Body.String()
		m := regexp.MustCompile(`hx-confirm="([^"]*)"`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no discard confirm in the board:\n%s", body)
		}
		return html.UnescapeString(m[1])
	}
	want := "Discard " + jobID + "? This deletes feature/" + jobID + " and its worktree. The job folder stays."
	if got := confirm(); got != want {
		t.Errorf("without a PR: got %q, want %q", got, want)
	}
	f.save(t, func(j *job.Job) { j.PR = "https://github.com/acme/shop/pull/42" })
	want = "Discard " + jobID + "? This closes PR #42 and deletes feature/" + jobID + " and its worktree. The job folder stays."
	if got := confirm(); got != want {
		t.Errorf("with a PR: got %q, want %q", got, want)
	}
}

var (
	boardSig = regexp.MustCompile(`hx-get="/board\?sig=([0-9a-f]+)"`)
	drawSig  = regexp.MustCompile(`id="drawer-poll"[^>]*hx-get="[^"]*[?&]sig=([0-9a-f]+)"`)
)

func sigIn(t *testing.T, re *regexp.Regexp, body string) string {
	t.Helper()
	m := re.FindStringSubmatch(html.UnescapeString(body))
	if m == nil {
		t.Fatalf("no sig in:\n%s", body)
	}
	return m[1]
}

func TestPollSig(t *testing.T) {
	f := newFixture(t)
	// The board: the page's sig gets 204, with the headers and no body.
	sig := sigIn(t, boardSig, f.do(t, http.MethodGet, "/board", nil).Body.String())
	if page := sigIn(t, boardSig, f.do(t, http.MethodGet, "/", nil).Body.String()); page != sig {
		t.Errorf("page sig %q, board sig %q", page, sig)
	}
	rec := f.do(t, http.MethodGet, "/board?sig="+sig, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || rec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Errorf("same sig: got %d, %d body bytes, CSP %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Security-Policy"))
	}
	f.save(t, func(j *job.Job) { j.Stage, j.WaitingFor = job.StageBuild, "" })
	rec = f.do(t, http.MethodGet, "/board?sig="+sig, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `data-stage="build"`) {
		t.Errorf("old sig: got %d, want 200 with the new stage", rec.Code)
	}
	// No sig always gets the fragment.
	if rec = f.do(t, http.MethodGet, "/board", nil); rec.Code != 200 {
		t.Errorf("no sig: got %d", rec.Code)
	}

	// The drawer's logs tab: a poll builds the head and the list, never the pane.
	f.writeDoc(t, "logs/builder-1.log", "first line\n")
	full := f.do(t, http.MethodGet, "/jobs/"+jobID+"?tab=logs", nil).Body.String()
	if !strings.Contains(full, `id="view"`) || !strings.Contains(full, "first line") {
		t.Fatalf("the full drawer lacks its pane:\n%s", full)
	}
	dsig := sigIn(t, drawSig, full)
	poll := "/jobs/" + jobID + "?tab=logs&pick=builder-1&sig="
	rec = f.do(t, http.MethodGet, poll+dsig, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || rec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Errorf("drawer, same sig: got %d, %d body bytes", rec.Code, rec.Body.Len())
	}
	f.writeDoc(t, "logs/reviewer-code-1.log", "second line\n")
	rec = f.do(t, http.MethodGet, poll+dsig, nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "reviewer-code-1") || !strings.Contains(body, `id="drawer-head"`) || !strings.Contains(body, `hx-swap-oob="true"`) {
		t.Errorf("drawer, old sig: got %d, want the new log and an OOB head:\n%s", rec.Code, body)
	}
	if strings.Contains(body, `id="view"`) || strings.Contains(body, "first line") {
		t.Error("a drawer poll built the pane")
	}
	if sigIn(t, drawSig, body) == dsig {
		t.Error("the poll's head carries the old sig")
	}

	// The clock alone never changes the drawer's sig, only the board's.
	g := newFixture(t)
	g.save(t, func(j *job.Job) { j.UpdatedAt = g.clock.Now().Add(-5 * time.Second) })
	bsig := sigIn(t, boardSig, g.do(t, http.MethodGet, "/board", nil).Body.String())
	dsig = sigIn(t, drawSig, g.do(t, http.MethodGet, "/jobs/"+jobID+"?tab=timeline", nil).Body.String())
	if err := g.clock.Sleep(t.Context(), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	rec = g.do(t, http.MethodGet, "/jobs/"+jobID+"?tab=timeline&sig="+dsig, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("drawer after the clock moved: got %d, %d body bytes, want 204", rec.Code, rec.Body.Len())
	}
	if rec = g.do(t, http.MethodGet, "/board?sig="+bsig, nil); rec.Code != 200 {
		t.Errorf("board after the clock moved: got %d, want 200 for the new ages", rec.Code)
	}
}

func TestPageTitleCount(t *testing.T) {
	f := newFixture(t)
	if body := f.do(t, http.MethodGet, "/", nil).Body.String(); !strings.Contains(body, "<title>(1) Software Factory – ") {
		t.Errorf("one waiting job: title lacks the count:\n%s", body)
	}
	f.save(t, func(j *job.Job) { j.Stage, j.WaitingFor = job.StageBuild, "" })
	if body := f.do(t, http.MethodGet, "/", nil).Body.String(); !strings.Contains(body, "<title>Software Factory – ") || strings.Contains(body, "<title>(") {
		t.Errorf("no job waiting: title has a count:\n%s", body)
	}
}

var (
	controlTag = regexp.MustCompile(`<(?:button|a|summary|textarea|input)[\s>][^>]*>`)
	idAttr     = regexp.MustCompile(`\sid="([^"]*)"`)
	disabled   = regexp.MustCompile(`\sdisabled[\s>=]`)
)

func TestControlIDs(t *testing.T) {
	f := newFixture(t)
	// A review ticket with a PR; the same job as an env ticket and as a failure with details.
	f.writeDoc(t, "docs/spec.md", "# Spec\n")
	f.writeDoc(t, "trip-1/build.md", "STATUS: READY\n")
	f.writeDoc(t, "logs/builder-1.log", "line\n")
	f.writeDoc(t, "reason.md", "why\n")
	states := map[string]func(*job.Job){
		"review": func(j *job.Job) { j.Stage, j.WaitingFor = job.StageHumanReview, job.WaitHumanReview },
		"env": func(j *job.Job) {
			j.Stage, j.WaitingFor, j.CapHit, j.ReasonFile = job.StageBuild, job.WaitFailure, job.CapEnv, filepath.Join(f.jobDir, "reason.md")
		},
		"failure": func(j *job.Job) {
			j.Stage, j.WaitingFor, j.Reason = job.StageBuild, job.WaitFailure, "build failed\nlast output line"
		},
		"card": func(j *job.Job) { j.Stage, j.WaitingFor = job.StageBuild, "" },
	}
	check := func(label string, fragments ...string) {
		t.Helper()
		seen := map[string]bool{}
		tags := 0
		for _, frag := range fragments {
			for _, tag := range controlTag.FindAllString(frag, -1) {
				if disabled.MatchString(tag) {
					continue
				}
				tags++
				m := idAttr.FindStringSubmatch(tag)
				switch {
				case m == nil:
					t.Errorf("%s: no id on %s", label, tag)
				case seen[m[1]]:
					t.Errorf("%s: id %q repeats", label, m[1])
				default:
					seen[m[1]] = true
				}
			}
		}
		if tags == 0 {
			t.Errorf("%s: no controls found", label)
		}
	}
	covers := map[string][]string{
		"review":  {`id="t-pr-` + jobID + `"`, `id="t-send-` + jobID + `"`},
		"card":    {`id="c-link-pr-` + jobID + `"`, `id="c-link-qa-` + jobID + `"`},
		"env":     {`id="t-why-` + jobID + `"`, `id="t-retry-` + jobID + `"`},
		"failure": {`id="t-details-` + jobID + `"`, `id="t-logs-` + jobID + `"`},
	}
	for name, mod := range states {
		f.save(t, func(j *job.Job) {
			j.CapHit, j.Reason, j.ReasonFile = "", "", ""
			j.PR, j.QAURL = "https://github.com/acme/shop/pull/42", "https://qa.example.com"
			mod(j)
		})
		board := f.do(t, http.MethodGet, "/board", nil).Body.String()
		for _, id := range covers[name] {
			if !strings.Contains(board, id) {
				t.Errorf("%s board lacks %s", name, id)
			}
		}
		check(name+" board", board)
		for _, tab := range tabs {
			check(name+" board and "+tab, board, f.do(t, http.MethodGet, "/jobs/"+jobID+"?tab="+tab, nil).Body.String())
		}
	}
}

func TestNewJobSize(t *testing.T) {
	f := newFixture(t)
	var detached [][]string
	ex := okRunner{}
	d := deps.Deps{
		Exec: ex, Spawner: spySpawner{detached: &detached}, Now: f.clock.Now, Log: func(string) {}, Self: "/bin/factory",
		Git: &git.Git{Exec: ex, Repo: f.repo}, GH: &git.GitHub{Exec: ex, Repo: f.repo},
	}
	f.handler = New(f.repo, port, d).Handler()
	page := f.do(t, http.MethodGet, "/", nil).Body.String()
	for _, want := range []string{`name="size"`, `<option value="">`, `<option value="small">`, `<option value="large">`} {
		if !strings.Contains(page, want) {
			t.Errorf("new-job dialog lacks %s", want)
		}
	}
	start := func(size string) *httptest.ResponseRecorder {
		return f.do(t, http.MethodPost, "/jobs", func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(url.Values{"feature": {"Fix a typo"}, "size": {size}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		})
	}
	for _, c := range []struct {
		size string
		flag []string
	}{{"", nil}, {"small", []string{"--small"}}, {"large", []string{"--large"}}} {
		detached = nil
		if rec := start(c.size); rec.Code != 200 {
			t.Fatalf("size %q: got %d %s", c.size, rec.Code, rec.Body.String())
		}
		want := append(append([]string{"/bin/factory", "new", "--repo", f.repo}, c.flag...), "--", "Fix a typo")
		if got := detached[0][:len(detached[0])-1]; !slices.Equal(got, want) {
			t.Errorf("size %q: argv %q, want %q", c.size, got, want)
		}
	}
	detached = nil
	if rec := start("huge"); rec.Code != http.StatusBadRequest || len(detached) != 0 {
		t.Errorf("unknown size: got %d, detached %v", rec.Code, detached)
	}
}

func TestDrawerShowsSizeAndRex(t *testing.T) {
	f := newFixture(t)
	drawer := func() string { return f.do(t, http.MethodGet, "/jobs/"+jobID, nil).Body.String() }
	if body := drawer(); strings.Contains(body, ">small<") || strings.Contains(body, "rex factory-") {
		t.Error("a large process job shows size or rex facts")
	}
	f.save(t, func(j *job.Job) { j.Size, j.Spawner = job.SizeSmall, "rex" })
	body := drawer()
	for _, want := range []string{">small<", ">rex factory-" + jobID + "<"} {
		if !strings.Contains(body, want) {
			t.Errorf("drawer lacks %s", want)
		}
	}
}
