package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	factory "github.com/marco-souza/nixos/stow/factory"
	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/handoff"
	"github.com/marco-souza/nixos/stow/factory/internal/harness"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

func TestMain(m *testing.M) {
	testkit.ClearGitEnv()
	os.Exit(m.Run())
}

// fakeRunner records every command and answers from a table keyed by the
// command's first two words.
type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string
	envs  []map[string]string
	out   map[string]string
}

func (f *fakeRunner) Run(_ context.Context, argv []string, o proc.Opts) (proc.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, argv)
	f.envs = append(f.envs, o.Env)
	key := strings.Join(argv[:min(2, len(argv))], " ")
	return proc.Result{Stdout: f.out[key]}, nil
}

func newTestRun(t *testing.T, f *fakeRunner) *run {
	t.Helper()
	repo := t.TempDir()
	paths := job.NewPaths(repo, "j1")
	d := deps.Deps{
		Exec: f,
		Git:  &git.Git{Exec: f, Repo: repo},
		GH:   &git.GitHub{Exec: f, Repo: repo},
		Now:  time.Now,
		Log:  func(string) {},
	}
	j := job.New(job.NewArgs{ID: "j1", Branch: "fea/j1", Base: "main", Feature: "x", Harness: config.Claude, Repo: repo, Now: time.Now()})
	return &run{repo: repo, paths: paths, cfg: config.Defaults(), deps: d, job: j}
}

func TestEnsurePRDoesNothingWhileNotAhead(t *testing.T) {
	f := &fakeRunner{out: map[string]string{"git rev-list": "0\n"}}
	r := newTestRun(t, f)
	if err := r.ensurePR(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if c[0] == "gh" {
			t.Fatalf("gh was called: %v", c)
		}
	}
	if len(f.calls) != 1 || f.calls[0][1] != "rev-list" {
		t.Fatalf("calls = %v, want only the rev-list count", f.calls)
	}
	if got := r.snapshot().PR; got != "" {
		t.Fatalf("PR = %q, want none", got)
	}
}

func TestPushProofSkipsHooksAndAddsOnlyTheProofFolder(t *testing.T) {
	f := &fakeRunner{out: map[string]string{"git write-tree": "tree1\n", "git commit-tree": "sha1\n"}}
	r := newTestRun(t, f)
	proofDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(proofDir, "ac1-x.txt"), []byte("$ x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha, err := pushProof(t.Context(), f, r.repo, proofDir, "j1", filepath.Join(t.TempDir(), "idx"))
	if err != nil {
		t.Fatal(err)
	}
	if sha != "sha1" {
		t.Fatalf("sha = %q", sha)
	}
	var adds, pushes [][]string
	for _, c := range f.calls {
		if slices.Contains(c, "add") {
			adds = append(adds, c)
		}
		if slices.Contains(c, "push") {
			pushes = append(pushes, c)
		}
	}
	wantAdd := []string{"git", "--work-tree=" + proofDir, "add", "-A", "."}
	if len(adds) != 1 || !slices.Equal(adds[0], wantAdd) {
		t.Fatalf("adds = %v, want one %v", adds, wantAdd)
	}
	wantPush := []string{"git", "push", "--no-verify", "--force", "origin", "sha1:refs/heads/factory-proof/j1"}
	if len(pushes) != 1 || !slices.Equal(pushes[0], wantPush) {
		t.Fatalf("pushes = %v, want one %v", pushes, wantPush)
	}
	for _, e := range f.envs {
		if e["GIT_INDEX_FILE"] == "" {
			t.Fatalf("a proof git call ran without its own index: %v", e)
		}
	}
}

func TestPushProofEmptyFolderPushesNothing(t *testing.T) {
	f := &fakeRunner{}
	sha, err := pushProof(t.Context(), f, t.TempDir(), t.TempDir(), "j1", filepath.Join(t.TempDir(), "idx"))
	if err != nil || sha != "" || len(f.calls) != 0 {
		t.Fatalf("sha=%q err=%v calls=%v", sha, err, f.calls)
	}
}

func TestConcurrentUpdatesDoNotRace(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	const n = 40
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := r.update(func(j *job.Job) { j.Running = append(j.Running, "w"+strconv.Itoa(i)) }); err != nil {
				t.Error(err)
			}
			_ = r.snapshot()
		})
	}
	wg.Wait()
	if got := len(r.snapshot().Running); got != n {
		t.Fatalf("running = %d, want %d", got, n)
	}
	saved, err := job.Load(r.paths.JobFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Running) != n {
		t.Fatalf("saved running = %d, want %d", len(saved.Running), n)
	}
}

func TestRenderTitle(t *testing.T) {
	tests := []struct {
		tmpl string
		v    map[string]string
		want string
	}{
		{"[{type}][{ticket}] {summary}", map[string]string{"type": "fix", "summary": "Raise the cache timeout"}, "[fix] Raise the cache timeout"},
		{"[{type}][{ticket}] {summary}", map[string]string{"type": "fix", "ticket": "ABC-1", "summary": "S"}, "[fix][ABC-1] S"},
		{"{summary}", map[string]string{"summary": "only"}, "only"},
	}
	for _, tt := range tests {
		if got := renderTitle(tt.tmpl, tt.v); got != tt.want {
			t.Errorf("renderTitle(%q) = %q, want %q", tt.tmpl, got, tt.want)
		}
	}
}

func TestDecisionFencesTheFullReason(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	j := r.snapshot()
	j.Stage, j.WaitingFor, j.Reason = job.StageNeedsHuman, job.WaitFailure, "git push failed (exit 1): boom\n\nline 1\nline 2"
	got := r.decision(j)
	if !strings.Contains(got, "```text\n"+j.Reason+"\n```") {
		t.Fatalf("decision = %q", got)
	}
}

func TestGrillTurnErrors(t *testing.T) {
	jobWith := func(t *testing.T, repo, body string) {
		t.Helper()
		p := job.NewPaths(repo, "j1")
		if err := os.MkdirAll(p.JobDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.JobFile, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, repo string)
		want  func(repo string) []string
		isCmd bool
	}{
		{"no job.json", func(*testing.T, string) {}, func(string) []string { return []string{"no job j1 (see: factory status)"} }, true},
		{"bad config", func(t *testing.T, repo string) {
			jobWith(t, repo, `{"version":3}`)
			if err := os.WriteFile(filepath.Join(repo, ".factory.json"), []byte(`{"nope":1}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(repo string) []string {
			return []string{filepath.Join(repo, ".factory.json"), `unknown field "nope"`}
		}, false},
		{"bad job version", func(t *testing.T, repo string) { jobWith(t, repo, `{"version":2}`) }, func(string) []string { return []string{"not a factory v"} }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := t.TempDir()
			c.setup(t, repo)
			_, err := GrillTurn(context.Background(), repo, "j1", deps.Deps{Now: time.Now, Log: func(string) {}}, nil)
			if err == nil {
				t.Fatal("err = nil")
			}
			for _, w := range c.want(repo) {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("err = %v, want it to contain %q", err, w)
				}
			}
			if isCommandError(err) != c.isCmd {
				t.Errorf("command error = %v, want %v (%v)", isCommandError(err), c.isCmd, err)
			}
			if !c.isCmd && strings.Contains(err.Error(), "no job") {
				t.Errorf("err = %v, must not say no job", err)
			}
		})
	}
}

func isCommandError(err error) bool {
	var ce *machine.CommandError
	return errors.As(err, &ce)
}

func TestStopLogsFullReason(t *testing.T) {
	var logged []string
	r := newTestRun(t, &fakeRunner{})
	r.deps.Notify = func(context.Context, string, string) {}
	r.deps.Log = func(l string) { logged = append(logged, l) }
	reason := "git push failed (exit 1): boom\n\ntail line 1\ntail line 2"
	r.job.Stage, r.job.WaitingFor, r.job.Reason = job.StageNeedsHuman, job.WaitFailure, reason
	r.stop(context.Background(), false)
	if all := strings.Join(logged, "\n"); !strings.Contains(all, "j1: "+reason) {
		t.Errorf("driver log lacks the full reason:\n%s", all)
	}
	act := detail(machine.Outcome{Kind: machine.OutcomeFailed, Reason: reason}, r.snapshot())
	if strings.Contains(act, "tail line") || !strings.Contains(act, "git push failed") {
		t.Errorf("activity detail = %q, want the summary line only", act)
	}
}

// agentSpawner runs each agent in the test: it writes the run script, calls
// act with the request and the attempt's task text, and writes act's exit
// code to the done file.
type agentSpawner struct {
	proc.InlineSpawner
	act func(req proc.SpawnRequest, task string) int
}

func (s agentSpawner) Start(_ context.Context, req proc.SpawnRequest) error {
	if _, err := proc.WriteRunScript("factory", req); err != nil {
		return err
	}
	task, err := os.ReadFile(strings.TrimSuffix(req.ScriptFile, ".sh") + ".task.md")
	if err != nil {
		return err
	}
	return os.WriteFile(req.DoneFile, []byte(strconv.Itoa(s.act(req, string(task)))+"\n"), 0o600)
}

// newAgentRun is a test run in the build stage whose agents are act.
func newAgentRun(t *testing.T, act func(req proc.SpawnRequest, task string) int) *run {
	t.Helper()
	r := newTestRun(t, &fakeRunner{})
	r.job.Stage = job.StageBuild
	r.job.Worktree = t.TempDir()
	r.deps.Roles = factory.Roles
	r.deps.Spawner = agentSpawner{act: act}
	r.deps.Sleep = func(context.Context, time.Duration) error { return nil }
	r.deps.CommandFor = func(string, harness.Files) string { return "true" }
	return r
}

// builderSpec writes nothing itself: the agent writes "ok" to its output to pass.
func builderSpec(r *run) agentSpec {
	return agentSpec{
		Role:       "builder-general",
		Kind:       handoff.Build,
		Output:     filepath.Join(r.paths.JobDir, "build.md"),
		Assignment: "Task T1",
		Check: func(text string) handoff.Check {
			return handoff.Check{OK: strings.TrimSpace(text) == "ok", Problem: "not ok"}
		},
		NoResume: true,
	}
}

func writeOK(t *testing.T, file string) {
	t.Helper()
	if err := os.WriteFile(file, []byte("ok\n"), 0o600); err != nil {
		t.Error(err)
	}
}

func loadRecord(t *testing.T, r *run, base string) job.AgentRecord {
	t.Helper()
	a, err := job.LoadAgentRecord(r.paths.AgentRecord(base))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func activity(t *testing.T, r *run) string {
	t.Helper()
	data, err := os.ReadFile(r.paths.ActivityLog)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestStartAgentWritesRecordAndEnv(t *testing.T) {
	var r *run
	r = newAgentRun(t, func(proc.SpawnRequest, string) int {
		writeOK(t, builderSpec(r).Output)
		return 0
	})
	s := builderSpec(r)
	if _, err := r.spawn(t.Context(), []agentSpec{s}); err != nil {
		t.Fatal(err)
	}
	got := loadRecord(t, r, "builder-general-1")
	if !uuidRE.MatchString(got.SessionID) {
		t.Errorf("session ID = %q, want a UUID", got.SessionID)
	}
	base := filepath.Join(r.paths.RunDir, "builder-general-1")
	want := job.AgentRecord{
		Base: "builder-general-1", Window: "builder-general", Role: "builder-general", SessionID: got.SessionID,
		Harness: "claude", Kind: "build", Output: s.Output, Assignment: "Task T1",
		System: base + ".system.md", Task: base + ".task.md", Script: base + ".sh",
		Log:  filepath.Join(r.paths.LogsDir, "builder-general-1.log"),
		Done: filepath.Join(r.paths.DoneDir, "builder-general-1"),
		Cwd:  r.job.Worktree,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("record =\n %+v\nwant\n %+v", got, want)
	}
	script, err := os.ReadFile(base + ".sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"export FACTORY_JOB='j1'",
		"export FACTORY_REPO='" + r.repo + "'",
		"export FACTORY_WINDOW='builder-general'",
		// Claude's Bash tool may give a blocking factory spawn this long.
		"export BASH_MAX_TIMEOUT_MS='2700000'",
	} {
		if !strings.Contains(string(script), line+"\n") {
			t.Errorf("run script lacks %q:\n%s", line, script)
		}
	}
}

// failThenUnblock runs a build whose agent fails both attempts, then routes
// the failure and applies an unblock with a decision file.
func failThenUnblock(t *testing.T, r *run) (decision string) {
	t.Helper()
	enterVisit(t, r)
	res, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].OK {
		t.Fatal("the first visit passed, want a failure")
	}
	return unblock(t, r)
}

func enterVisit(t *testing.T, r *run) {
	t.Helper()
	if err := r.enterVisit(); err != nil {
		t.Fatal(err)
	}
}

// unblock routes a failure of the build stage and applies an unblock with a
// decision file, then enters the stage again as the driver's step does.
func unblock(t *testing.T, r *run) (decision string) {
	t.Helper()
	decision = filepath.Join(r.paths.JobDir, "decision-1.md")
	j, err := machine.Route(r.snapshot(), machine.Outcome{Kind: machine.OutcomeFailed, Stage: job.StageBuild, Reason: "blocked"}, r.limits(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if j, err = machine.Apply(j, machine.Command{Kind: machine.CmdUnblock, File: decision}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.update(func(cur *job.Job) { *cur = j }); err != nil {
		t.Fatal(err)
	}
	enterVisit(t, r)
	return decision
}

func TestUnblockResumesLastSession(t *testing.T) {
	var r *run
	r = newAgentRun(t, func(_ proc.SpawnRequest, task string) int {
		if !strings.Contains(task, "decision-1.md") {
			return 1
		}
		writeOK(t, builderSpec(r).Output)
		return 0
	})
	decision := failThenUnblock(t, r)
	last := loadRecord(t, r, "builder-general-2")
	// The real command line: the run script is written, not run.
	r.deps.CommandFor = nil

	res, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)})
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].OK {
		t.Fatalf("resumed agent failed: %s", res[0].Problem)
	}
	got := loadRecord(t, r, "builder-general-3")
	if got.SessionID != last.SessionID {
		t.Errorf("session ID = %q, want the last one, %q", got.SessionID, last.SessionID)
	}
	task, err := os.ReadFile(got.Task)
	if err != nil {
		t.Fatal(err)
	}
	want := "The human settled what stopped you. Their decision is in `" + decision +
		"`. Read it, finish your task, and rewrite your Output file: `" + builderSpec(r).Output + "`."
	if !strings.Contains(string(task), want) {
		t.Errorf("task = %q, want it to contain %q", task, want)
	}
	if log := activity(t, r); !strings.Contains(log, "resume builder-general-3 (claude)") {
		t.Errorf("activity log lacks the resume:\n%s", log)
	}
	script, err := os.ReadFile(got.Script)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "claude -p ") || !strings.Contains(string(script), " --resume "+last.SessionID+" ") {
		t.Errorf("run script does not resume %s:\n%s", last.SessionID, script)
	}
}

func TestRetryAfterResumeRunsFresh(t *testing.T) {
	r := newAgentRun(t, func(proc.SpawnRequest, string) int { return 1 })
	failThenUnblock(t, r)
	if _, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)}); err != nil {
		t.Fatal(err)
	}
	resumed, retry := loadRecord(t, r, "builder-general-3"), loadRecord(t, r, "builder-general-4")
	if retry.SessionID == resumed.SessionID || !uuidRE.MatchString(retry.SessionID) {
		t.Errorf("retry session ID = %q, want a new one (resumed %q)", retry.SessionID, resumed.SessionID)
	}
	if log := activity(t, r); !strings.Contains(log, "start builder-general-4 (claude") {
		t.Errorf("the retry did not start fresh:\n%s", log)
	}
}

func TestResumeWithoutRecordRunsFresh(t *testing.T) {
	var r *run
	r = newAgentRun(t, func(proc.SpawnRequest, string) int {
		writeOK(t, builderSpec(r).Output)
		return 0
	})
	enterVisit(t, r)
	r.job.ResumeWith = filepath.Join(r.paths.JobDir, "decision-1.md")
	// Neither a child's record nor one without a session can be resumed.
	for _, a := range []job.AgentRecord{
		{Base: "child", Role: "builder-general", Parent: "builder-general", SessionID: "s-child"},
		{Base: "nosession", Role: "builder-general"},
	} {
		if err := job.SaveAgentRecord(r.paths.AgentRecord(a.Base), a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)}); err != nil {
		t.Fatal(err)
	}
	got := loadRecord(t, r, "builder-general-1")
	if !uuidRE.MatchString(got.SessionID) {
		t.Errorf("session ID = %q, want a new UUID", got.SessionID)
	}
	log := activity(t, r)
	if strings.Contains(log, "resume") || !strings.Contains(log, "start builder-general (claude") {
		t.Errorf("want a fresh start:\n%s", log)
	}
}

// The build stage spawns one builder per plan task, in turn. After an unblock
// only the stuck task's builder resumes; the next task's runs fresh.
func TestUnblockResumesOnlyTheStuckSpawn(t *testing.T) {
	var r *run
	t1 := func() agentSpec { return builderSpec(r) }
	t2 := func() agentSpec { return t2Spec(r) }
	r = newAgentRun(t, func(_ proc.SpawnRequest, task string) int {
		switch {
		case strings.Contains(task, "decision-1.md") && strings.Contains(task, t1().Output):
			writeOK(t, t1().Output)
		case strings.Contains(task, t2().Output):
			writeOK(t, t2().Output)
		default:
			return 1
		}
		return 0
	})
	failThenUnblock(t, r)
	stuck := loadRecord(t, r, "builder-general-2")
	for _, s := range []agentSpec{t1(), t2()} {
		res, err := r.spawn(t.Context(), []agentSpec{s})
		if err != nil {
			t.Fatal(err)
		}
		if !res[0].OK {
			t.Fatalf("%s: %s", s.Output, res[0].Problem)
		}
	}
	if got := loadRecord(t, r, "builder-general-3"); got.SessionID != stuck.SessionID {
		t.Errorf("T1 session ID = %q, want the stuck one, %q", got.SessionID, stuck.SessionID)
	}
	if got := loadRecord(t, r, "builder-general-4"); got.SessionID == stuck.SessionID || !uuidRE.MatchString(got.SessionID) {
		t.Errorf("T2 session ID = %q, want a new one", got.SessionID)
	}
	log := activity(t, r)
	if !strings.Contains(log, "start builder-general-4 (claude") || strings.Contains(log, "resume builder-general-4") {
		t.Errorf("T2 did not start fresh:\n%s", log)
	}
	if got := r.snapshot().ResumeWith; got != "" {
		t.Errorf("ResumeWith = %q after the stuck spawn, want it cleared", got)
	}
}

func t2Spec(r *run) agentSpec {
	s := builderSpec(r)
	s.Output, s.Assignment = filepath.Join(r.paths.JobDir, "build-t2.md"), "Task T2"
	return s
}

// T1 was built, then the stage failed on something that is no agent (a
// push): after the unblock, T2's builder has no session of its own to resume.
func TestUnblockAfterNonAgentFailureRunsFresh(t *testing.T) {
	var r *run
	r = newAgentRun(t, func(req proc.SpawnRequest, _ string) int {
		if strings.HasSuffix(req.Window, "-2") {
			writeOK(t, t2Spec(r).Output)
		} else {
			writeOK(t, builderSpec(r).Output)
		}
		return 0
	})
	enterVisit(t, r)
	if _, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)}); err != nil {
		t.Fatal(err)
	}
	t1 := loadRecord(t, r, "builder-general-1")
	unblock(t, r)
	if _, err := r.spawn(t.Context(), []agentSpec{t2Spec(r)}); err != nil {
		t.Fatal(err)
	}
	got := loadRecord(t, r, "builder-general-2")
	if got.SessionID == t1.SessionID || !uuidRE.MatchString(got.SessionID) {
		t.Errorf("T2 session ID = %q, want a new one (T1 %q)", got.SessionID, t1.SessionID)
	}
	if got.Assignment != "Task T2" {
		t.Errorf("assignment = %q, want Task T2", got.Assignment)
	}
	if log := activity(t, r); strings.Contains(log, "resume") {
		t.Errorf("want a fresh start:\n%s", log)
	}
}

// A session from an earlier visit, such as the last trip's reviewer, is not
// the one that got stuck.
func TestResumeSkipsEarlierVisits(t *testing.T) {
	var r *run
	reviewer := func() agentSpec {
		s := builderSpec(r)
		s.Role, s.Kind, s.Assignment = "reviewer-code", handoff.Review, "Review the trip"
		return s
	}
	r = newAgentRun(t, func(proc.SpawnRequest, string) int {
		writeOK(t, reviewer().Output)
		return 0
	})
	old := job.AgentRecord{Base: "earlier-trip", Role: "reviewer-code", SessionID: "s-old", Output: reviewer().Output, Assignment: reviewer().Assignment}
	file := r.paths.AgentRecord(old.Base)
	if err := job.SaveAgentRecord(file, old); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, past, past); err != nil {
		t.Fatal(err)
	}
	enterVisit(t, r)
	r.job.ResumeWith = filepath.Join(r.paths.JobDir, "decision-1.md")
	if _, err := r.spawn(t.Context(), []agentSpec{reviewer()}); err != nil {
		t.Fatal(err)
	}
	if got := loadRecord(t, r, "reviewer-code-1"); got.SessionID == old.SessionID {
		t.Errorf("resumed the earlier visit's session %q", got.SessionID)
	}
	if log := activity(t, r); strings.Contains(log, "resume") {
		t.Errorf("want a fresh start:\n%s", log)
	}
}

// failingSpawner cannot start anything.
type failingSpawner struct{ proc.InlineSpawner }

func (failingSpawner) Start(context.Context, proc.SpawnRequest) error {
	return errors.New("no terminal")
}

func TestFailedStartLeavesNoRecord(t *testing.T) {
	r := newAgentRun(t, nil)
	r.deps.Spawner = failingSpawner{}
	if _, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)}); err == nil {
		t.Fatal("spawn succeeded, want the start error")
	}
	if _, err := os.Stat(r.paths.AgentRecord("builder-general-1")); !os.IsNotExist(err) {
		t.Errorf("record of an agent that never started: %v", err)
	}
}

// attachSpawner starts agents that never finish on their own and whose
// windows are dead at once, as when `factory attach` killed the agent.
type attachSpawner struct {
	proc.InlineSpawner
	start func(req proc.SpawnRequest)
}

func (s attachSpawner) Start(_ context.Context, req proc.SpawnRequest) error {
	s.start(req)
	return nil
}

func TestAttachedAgentNotGone(t *testing.T) {
	r := newAgentRun(t, nil)
	s := builderSpec(r)
	var req proc.SpawnRequest
	r.deps.Spawner = attachSpawner{start: func(q proc.SpawnRequest) {
		req = q
		if err := os.WriteFile(r.paths.Attached("builder-general-1"), nil, 0o600); err != nil {
			t.Error(err)
		}
	}}
	// The human quits the TUI after a few polls, hours past the agent's
	// timeout: the output and the done file land.
	clock := testkit.NewFakeClock()
	r.deps.Now = clock.Now
	sleeps := 0
	r.deps.Sleep = func(ctx context.Context, _ time.Duration) error {
		if err := clock.Sleep(ctx, time.Hour); err != nil {
			return err
		}
		if sleeps++; sleeps == 3 {
			writeOK(t, s.Output)
			if err := os.WriteFile(req.DoneFile, []byte("0\n"), 0o600); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	res, err := r.spawn(t.Context(), []agentSpec{s})
	if err != nil {
		t.Fatal(err)
	}
	if !res[0].OK {
		t.Fatalf("result = %+v, want OK", res[0])
	}
	if _, err := os.Stat(r.paths.AgentRecord("builder-general-2")); !os.IsNotExist(err) {
		t.Errorf("the attached agent was retried: %v", err)
	}
}

// smallRun is a small job in trip 1 of the build stage, with its PR open.
func smallRun(t *testing.T, act func(req proc.SpawnRequest, task string) int) *run {
	t.Helper()
	r := newAgentRun(t, act)
	r.job.Size, r.job.Trip = job.SizeSmall, 1
	r.job.Trips = []job.TripRecord{{Cycle: 1, Trip: 1, Reviews: map[string]string{}, Validations: map[string]string{}}}
	r.job.PR = "https://github.com/o/r/pull/1"
	return r
}

func writeFile(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil { //nolint:gosec // a test's temp folder
		t.Error(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil { //nolint:gosec // a test's temp folder
		t.Error(err)
	}
}

var outputLine = regexp.MustCompile(`(?m)^Output: (.+)$`)

func TestSmallBuildSingleBuilder(t *testing.T) {
	const upsize = "STATUS: UPSIZE\n\nThe change needs a design.\nThree packages move.\n"
	cases := []struct {
		name, output string
		want         machine.Outcome
		// problem is in the failure reason.
		problem string
		built   []string
	}{
		{
			"READY pushes", "STATUS: READY\n\n# Build\n\n## T1: the change (general)\nBuilt.\n",
			machine.Outcome{Kind: machine.OutcomeDone, Stage: job.StageBuild},
			"",
			[]string{"T1"},
		},
		{
			"UPSIZE is done with its verdict and reason", upsize,
			machine.Outcome{Kind: machine.OutcomeDone, Stage: job.StageBuild, Verdict: "UPSIZE", Reason: "The change needs a design.\nThree packages move."},
			"", nil,
		},
		{
			"BLOCKED fails", "STATUS: BLOCKED\n\n## T1: x (general)\n\n### Blocked\nNo access to the API.\n",
			machine.Outcome{Kind: machine.OutcomeFailed, Stage: job.StageBuild},
			"builder-general: T1 blocked: No access to the API.", nil,
		},
		{
			"no T1 section fails", "STATUS: READY\n\n# Build\n",
			machine.Outcome{Kind: machine.OutcomeFailed, Stage: job.StageBuild},
			`no "## T1" section`, nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var tasks []string
			r := smallRun(t, func(_ proc.SpawnRequest, task string) int {
				tasks = append(tasks, task)
				writeFile(t, outputLine.FindStringSubmatch(task)[1], c.output)
				return 0
			})
			feedback := filepath.Join(r.paths.JobDir, "feedback-1.md")
			r.job.ReasonFile = feedback
			enterVisit(t, r)
			o, err := build(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			if c.problem != "" {
				if !strings.Contains(o.Reason, c.problem) {
					t.Errorf("reason = %q, want it to contain %q", o.Reason, c.problem)
				}
				o.Reason = ""
			}
			want := c.want
			if want.Verdict == "UPSIZE" {
				// The reason reaches the planner in the build notes.
				want.ReasonFile = r.out(handoff.Build, "")
			}
			if !reflect.DeepEqual(o, want) {
				t.Errorf("outcome = %+v, want %+v", o, want)
			}
			if len(tasks) == 0 {
				t.Fatal("no builder ran")
			}
			rec := loadRecord(t, r, "builder-general-1")
			if rec.Assignment != "Small job: build the requirements as one task, T1. Plan it yourself; there is no spec." {
				t.Errorf("assignment = %q", rec.Assignment)
			}
			if want := "Inputs: " + r.paths.Doc("requirements") + ", " + feedback + "\n"; !strings.Contains(tasks[0], want) {
				t.Errorf("task lacks %q:\n%s", want, tasks[0])
			}
			if got := r.snapshot().Trips[0].Built; !slices.Equal(got, c.built) {
				t.Errorf("built = %v, want %v", got, c.built)
			}
		})
	}
}

func TestSmallReviewCodeOnly(t *testing.T) {
	var roles []string
	var mu sync.Mutex
	r := smallRun(t, func(req proc.SpawnRequest, task string) int {
		mu.Lock()
		roles = append(roles, req.Window)
		mu.Unlock()
		writeFile(t, outputLine.FindStringSubmatch(task)[1], "VERDICT: PASS\n\nFine.\n")
		return 0
	})
	r.job.Stage = job.StageReview
	enterVisit(t, r)
	// There is no spec: a small job never plans.
	o, err := review(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if o.Kind != machine.OutcomeDone {
		t.Fatalf("outcome = %+v", o)
	}
	if !slices.Equal(roles, []string{"reviewer-code"}) {
		t.Errorf("reviewers = %v, want only reviewer-code", roles)
	}
	if got := r.snapshot().Trips[0].Reviews; !reflect.DeepEqual(got, map[string]string{"code": "PASS"}) {
		t.Errorf("reviews = %v", got)
	}
}

func TestSmallJudgeMayUpsize(t *testing.T) {
	r := smallRun(t, func(_ proc.SpawnRequest, task string) int {
		writeFile(t, outputLine.FindStringSubmatch(task)[1], "VERDICT: UPSIZE\n\nIt needs several builders.\n")
		return 0
	})
	r.job.Stage = job.StageBuildJudge
	enterVisit(t, r)
	o, err := buildJudge(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if o.Kind != machine.OutcomeDone || o.Verdict != "UPSIZE" || o.Reason != "It needs several builders." {
		t.Errorf("outcome = %+v", o)
	}
	want := "Small job: judge trip 1: weigh the review against the requirements; there is no spec."
	if got := loadRecord(t, r, "build-judge-1").Assignment; got != want {
		t.Errorf("assignment = %q, want %q", got, want)
	}
}

func TestUpsizeNotesTheReason(t *testing.T) {
	r := smallRun(t, func(_ proc.SpawnRequest, task string) int {
		writeFile(t, outputLine.FindStringSubmatch(task)[1], "STATUS: UPSIZE\n\nThe change needs a design.\nMore.\n")
		return 0
	})
	if err := r.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if j := r.snapshot(); j.Stage != job.StageTechDiscovery || j.Size != job.SizeLarge {
		t.Errorf("stage %s size %q, want tech-discovery large", j.Stage, j.Size)
	}
	log := activity(t, r)
	for _, line := range []string{"build → tech-discovery (UPSIZE)\n", "upsize: The change needs a design.\n"} {
		if !strings.Contains(log, line) {
			t.Errorf("activity lacks %q:\n%s", line, log)
		}
	}
}

func TestRequirementsSizeUnlessFlagged(t *testing.T) {
	doc := "# T\n\nDeliverable: pr\nSize: small\n\n## Intent\n## Requirements\n## Decisions\n## Access\nNone.\n"
	for _, c := range []struct{ flag, want job.Size }{{"", job.SizeSmall}, {job.SizeLarge, job.SizeLarge}} {
		r := newTestRun(t, &fakeRunner{})
		r.job.Size = c.flag
		writeFile(t, r.paths.Doc("requirements"), doc)
		if _, err := requirements(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if got := r.snapshot().Size; got != c.want {
			t.Errorf("flag %q: size = %q, want %q", c.flag, got, c.want)
		}
	}
}

// leftoverSpawner has every agent alive and records kills.
type leftoverSpawner struct {
	proc.InlineSpawner
	killed []string
}

func (*leftoverSpawner) IsAlive(string, string) bool { return true }
func (s *leftoverSpawner) Kill(_, window string)     { s.killed = append(s.killed, window) }

// A driver restarted while a human is attached leaves the human's TUI be.
func TestStopLeftoversSkipsAttached(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	sp := &leftoverSpawner{}
	r.deps.Spawner = sp
	if err := os.MkdirAll(r.paths.RunDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []job.AgentRecord{
		{Base: "builder-general-2", Window: "builder-general-2", Role: "builder-general"},
		{Base: "reviewer-code-1", Window: "reviewer-code", Role: "reviewer-code"},
	} {
		if err := job.SaveAgentRecord(r.paths.AgentRecord(rec.Base), rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(r.paths.Attached("builder-general-2"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.job.Running = []string{"builder-general-2", "reviewer-code"}
	if err := r.stopLeftovers(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"reviewer-code"}; !reflect.DeepEqual(sp.killed, want) {
		t.Errorf("killed %v, want %v", sp.killed, want)
	}
	if got := r.snapshot().Running; len(got) != 0 {
		t.Errorf("running = %v, want none", got)
	}
}

// Only the ceiling is raised: every other Bash call keeps claude's 2 min
// default, so a hung command doesn't take the agent's whole budget.
func TestStartAgentKeepsBashDefaultTimeout(t *testing.T) {
	var r *run
	r = newAgentRun(t, func(proc.SpawnRequest, string) int {
		writeOK(t, builderSpec(r).Output)
		return 0
	})
	if _, err := r.spawn(t.Context(), []agentSpec{builderSpec(r)}); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(r.paths.RunDir, "builder-general-1.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(script), "BASH_DEFAULT_TIMEOUT_MS") {
		t.Errorf("run script sets the Bash default timeout:\n%s", script)
	}
}
