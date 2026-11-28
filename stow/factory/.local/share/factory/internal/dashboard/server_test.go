package dashboard

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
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

type okRunner struct{}

func (okRunner) Run(context.Context, []string, proc.Opts) (proc.Result, error) {
	return proc.Result{}, nil
}

// fixture is a repo with one job waiting for review, and its handler.
type fixture struct {
	repo    string
	jobDir  string
	handler http.Handler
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
	d := deps.Deps{
		Exec: ex, Spawner: noSpawner{}, Now: time.Now, Log: func(string) {},
		Git: &git.Git{Exec: ex, Repo: repo}, GH: &git.GitHub{Exec: ex, Repo: repo},
	}
	return fixture{repo: repo, jobDir: p.JobDir, handler: New(repo, port, d).Handler()}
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
	f.writeDoc(t, "docs/design.md", "# Design\n\n<script>alert(1)</script>\n\n[bad](javascript:alert(1)) and [ok](https://example.com)\n\n<img src=x onerror=alert(1)>\n\n![shot](proof/a.png) [rel](../x.md)\n")
	body := f.do(t, http.MethodGet, "/jobs/"+jobID+"/doc?path=docs/design.md", nil).Body.String()
	for _, bad := range []string{"<script", "javascript:", "onerror", "<img src=x"} {
		if strings.Contains(body, bad) {
			t.Errorf("rendered doc contains %q:\n%s", bad, body)
		}
	}
	for _, want := range []string{`href="https://example.com"`, `/jobs/` + jobID + `/file?path=docs%2Fproof%2Fa.png`} {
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
		`title="product: PASS">prod ✓`, `title="security: ESCALATE">sec !`, `title="code: CHANGES">code ✗`, `title="judge: pending">judge …`,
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
	for _, want := range []string{`title="capacity: FAIL">cap ✗`, `title="e2e: pending">e2e …`, `title="user: PASS">user ✓`} {
		if !strings.Contains(got, want) {
			t.Errorf("validation chips lack %q", want)
		}
	}
	if strings.Contains(got, "prod ✓") || strings.Index(got, "e2e …") > strings.Index(got, "user ✓") || strings.Index(got, "user ✓") > strings.Index(got, "cap ✗") {
		t.Error("validation row is not alone and in validator order")
	}
	// Finished jobs show none.
	f.save(t, func(j *job.Job) { j.Stage = job.StageDone })
	if got = board(); strings.Contains(got, `class="chip`) {
		t.Error("a done job shows chips")
	}
	f.save(t, func(j *job.Job) { j.Stage = job.StageDiscarded })
	if got = f.do(t, http.MethodGet, "/board?discarded=1", nil).Body.String(); strings.Contains(got, `class="chip`) {
		t.Error("a discarded job shows chips")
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
