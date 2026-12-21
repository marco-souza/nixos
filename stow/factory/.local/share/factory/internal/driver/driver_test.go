package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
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

func TestProofsResetAfterFeedbackChangesCycle(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	j := r.snapshot()
	j.Cycle, j.ProofCycle = 2, 1
	if err := job.Save(r.paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = r.update(func(current *job.Job) { *current = j })
	if err := os.MkdirAll(r.paths.ProofDir, 0o750); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(r.paths.ProofDir, "ac1-old.txt")
	if err := os.WriteFile(old, []byte("stale proof"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.resetProofsForNewCycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("stale proof remains: %v", err)
	}
	if got := r.snapshot().ProofCycle; got != 2 {
		t.Fatalf("proof cycle = %d, want 2", got)
	}
}

func TestQueuedFeedbackAppliesAtCheckpoint(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	j := r.snapshot()
	j.Stage, j.WaitingFor, j.Circuit = job.StageBuild, "", job.CircuitShort
	j.Trip, j.Trips = 1, []job.TripRecord{{Cycle: 1, Trip: 1}}
	if err := job.Save(r.paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = r.update(func(current *job.Job) { *current = j })
	if err := os.MkdirAll(r.paths.FeedbackQueueDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	queued := r.paths.PendingFeedback(2)
	if err := os.WriteFile(queued, []byte("# Feedback 2 for j1\n\n## Note\n\nFix the edge case.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.applyQueuedFeedback(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := r.snapshot()
	if got.Stage != job.StageBuild || got.Cycle != 2 || got.FeedbackCount != 2 || got.ReasonFile != r.paths.Feedback(2) {
		t.Fatalf("after applying queued feedback: %+v", got)
	}
	if _, err := os.Stat(queued); !os.IsNotExist(err) {
		t.Fatalf("queue item remains after durable apply: %v", err)
	}
	text, err := os.ReadFile(r.paths.Feedback(2))
	if err != nil || !strings.Contains(string(text), "Fix the edge case.") {
		t.Fatalf("applied feedback file = %q, err = %v", text, err)
	}
}

type stuckSpawner struct{}

func (stuckSpawner) Start(context.Context, proc.SpawnRequest) error { return nil }
func (stuckSpawner) IsAlive(string, string) bool                    { return true }
func (stuckSpawner) Kill(string, string)                            {}
func (stuckSpawner) KillAgents(string)                              {}
func (stuckSpawner) RespawnDriver(string, string, string) error     { return nil }

func TestStopLeftoversRefusesUnconfirmedClosure(t *testing.T) {
	r := newTestRun(t, &fakeRunner{})
	r.deps.Spawner = stuckSpawner{}
	if err := r.update(func(j *job.Job) { j.Running = []string{"worker-1"} }); err != nil {
		t.Fatal(err)
	}
	if err := r.stopLeftovers(); err == nil {
		t.Fatal("continued despite uncertain worker closure")
	}
	if got := r.snapshot().Running; !slices.Equal(got, []string{"worker-1"}) {
		t.Fatalf("running workers cleared without confirmation: %v", got)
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
