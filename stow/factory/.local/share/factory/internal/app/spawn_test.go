package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	factory "github.com/marco-souza/nixos/stow/factory"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/harness"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

// childSpawner records the children it starts and runs act for each,
// standing in for the child agent. Children are alive unless dead says not.
type childSpawner struct {
	proc.InlineSpawner
	mu      sync.Mutex
	started []proc.SpawnRequest
	killed  []string
	dead    map[string]bool
	act     func(req proc.SpawnRequest)
}

func (s *childSpawner) Start(_ context.Context, req proc.SpawnRequest) error {
	s.mu.Lock()
	s.started = append(s.started, req)
	s.mu.Unlock()
	if s.act != nil {
		s.act(req)
	}
	return nil
}

func (s *childSpawner) IsAlive(_, window string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.dead[window]
}

func (s *childSpawner) Kill(_, window string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.killed = append(s.killed, window)
}

type spawnEnv struct {
	repo  string
	paths job.Paths
	j     job.Job
	sp    *childSpawner
	d     deps.Deps
}

// newSpawnEnv is a running job whose agent tech-discoverer, of role
// parentRole, asks for subagents.
func newSpawnEnv(t *testing.T, parentRole string) *spawnEnv {
	t.Helper()
	repo := t.TempDir()
	j := job.New(job.NewArgs{ID: "demo", Branch: "feature/demo", Base: "main", Feature: "Demo", Repo: repo, Harness: "claude", Now: time.Now()})
	j.Stage = job.StageTechDiscovery
	j.WaitingFor = ""
	j.WaitingSince = nil
	j.Worktree = t.TempDir()
	paths := job.NewPaths(repo, j.ID)
	if err := job.Save(paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(paths.RunDir, "tech-discoverer-1")
	parent := job.AgentRecord{
		Base: "tech-discoverer-1", Window: "tech-discoverer", Role: parentRole, SessionID: attachSession, Harness: "claude",
		Kind: "tech-discovery", Output: paths.Doc("tech-discovery"), Assignment: "Explore",
		System: b + ".system.md", Task: b + ".task.md", Script: b + ".sh",
		Log: filepath.Join(paths.LogsDir, "tech-discoverer-1.log"), Done: filepath.Join(paths.DoneDir, "tech-discoverer-1"), Cwd: j.Worktree,
	}
	if err := job.SaveAgentRecord(paths.AgentRecord(parent.Base), parent); err != nil {
		t.Fatal(err)
	}
	clock := testkit.NewFakeClock()
	e := &spawnEnv{repo: repo, paths: paths, j: j, sp: &childSpawner{}}
	e.d = deps.Deps{
		Spawner: e.sp, Roles: factory.Roles, Self: "factory", Now: clock.Now, Sleep: clock.Sleep,
		Log: func(string) {},
	}
	return e
}

// answer is an act that writes text to the child's output and exits with code.
func (e *spawnEnv) answer(t *testing.T, text string, code string) func(proc.SpawnRequest) {
	return func(req proc.SpawnRequest) {
		if text != "-" {
			if err := os.WriteFile(filepath.Join(e.paths.RunDir, req.Window+".out.md"), []byte(text), 0o600); err != nil {
				t.Error(err)
			}
		}
		if err := os.WriteFile(req.DoneFile, []byte(code+"\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
}

func TestSpawnRefusals(t *testing.T) {
	tests := []struct {
		name, parent, role, task, want string
	}{
		{"no parent", "", "helper", "Where is the router?", "factory spawn runs inside a factory agent"},
		{"a subagent", "tech-discoverer.helper-1", "helper", "Where is the router?", "subagents can't spawn subagents"},
		{"an include", "tech-discoverer", "_common", "Where is the router?", "no role _common"},
		{"an unknown role", "tech-discoverer", "nope", "Where is the router?", "no role nope"},
		{"no task", "tech-discoverer", "helper", "  ", "factory spawn needs a task"},
		{"no such agent", "ghost", "helper", "Where is the router?", "demo has no agent ghost"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSpawnEnv(t, "tech-discoverer")
			_, err := Spawn(t.Context(), e.repo, "demo", tt.parent, tt.role, tt.task, e.d)
			var ce *machine.CommandError
			if !errors.As(err, &ce) || ce.Msg != tt.want {
				t.Fatalf("err = %v, want the refusal %q", err, tt.want)
			}
			if len(e.sp.started) != 0 {
				t.Errorf("started %d children, want none", len(e.sp.started))
			}
		})
	}
}

func TestSpawnRunsChild(t *testing.T) {
	e := newSpawnEnv(t, "tech-discoverer")
	// A real background process: the fake agent reads its Output from the task.
	e.d.Spawner = proc.ProcessSpawner{Repo: e.repo, Self: "true"}
	e.d.Self = "true"
	e.d.Now = time.Now
	e.d.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
			return nil
		}
	}
	var gotRole string
	var gotFiles harness.Files
	e.d.CommandFor = func(role string, f harness.Files) string {
		gotRole, gotFiles = role, f
		return `out=$(sed -n 's/^Output: //p' ` + proc.Shq(f.Task) + `) && printf 'The router is in src/router.go.\n' > "$out"`
	}
	// An mtime in the past, so any write would show.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(e.paths.JobFile, past, past); err != nil {
		t.Fatal(err)
	}

	text, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
	if err != nil {
		t.Fatal(err)
	}
	if want := "The router is in src/router.go.\n"; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}

	const base = "tech-discoverer.helper-1"
	rb := filepath.Join(e.paths.RunDir, base)
	rec, err := job.LoadAgentRecord(e.paths.AgentRecord(base))
	if err != nil {
		t.Fatal(err)
	}
	if rec.SessionID == "" || rec.SessionID == attachSession {
		t.Errorf("session ID = %q, want a fresh one", rec.SessionID)
	}
	want := job.AgentRecord{
		Base: base, Window: base, Role: "helper", Parent: "tech-discoverer", SessionID: rec.SessionID, Harness: "claude",
		Output: filepath.Join(e.paths.RunDir, base+".out.md"), Assignment: "Where is the router?",
		System: rb + ".system.md", Task: rb + ".task.md", Script: rb + ".sh",
		Log: filepath.Join(e.paths.LogsDir, base+".log"), Done: filepath.Join(e.paths.DoneDir, base), Cwd: e.j.Worktree,
	}
	if !reflect.DeepEqual(rec, want) {
		t.Errorf("record = %+v\nwant     %+v", rec, want)
	}
	if want := (harness.Files{System: want.System, Task: want.Task, Harness: "claude", SessionID: rec.SessionID}); gotRole != "helper" || gotFiles != want {
		t.Errorf("CommandFor(%q, %+v), want helper, %+v", gotRole, gotFiles, want)
	}
	task, err := os.ReadFile(want.Task)
	if err != nil {
		t.Fatal(err)
	}
	prompt := harness.TaskPrompt(harness.TaskContext{Job: e.j, Paths: e.paths, Assignment: "Where is the router?", Output: want.Output})
	if string(task) != prompt+"\n" {
		t.Errorf("task = %q, want %q", task, prompt+"\n")
	}
	script, err := os.ReadFile(want.Script)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"export FACTORY_JOB='demo'\n",
		"export FACTORY_REPO=" + proc.Shq(e.repo) + "\n",
		"export FACTORY_WINDOW='" + base + "'\n",
		"cd " + proc.Shq(e.j.Worktree) + " ",
	} {
		if !strings.Contains(string(script), line) {
			t.Errorf("run script lacks %q:\n%s", line, script)
		}
	}
	activity, err := os.ReadFile(e.paths.ActivityLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(activity), "spawn "+base+" (claude)\n") {
		t.Errorf("activity.log lacks the spawn line:\n%s", activity)
	}
	after, err := os.Stat(e.paths.JobFile)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(past) {
		t.Errorf("job.json was written: mtime %v, want %v", after.ModTime(), past)
	}
}

func TestSpawnToolIntersection(t *testing.T) {
	// helper has no edit or write; the child builder-general has both.
	e := newSpawnEnv(t, "helper")
	e.sp.act = e.answer(t, "Done.\n", "0")

	if _, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "builder-general", "Fix the typo in README.md", e.d); err != nil {
		t.Fatal(err)
	}
	if len(e.sp.started) != 1 {
		t.Fatalf("started %d children, want 1", len(e.sp.started))
	}
	req := e.sp.started[0]
	const base = "tech-discoverer.builder-general-1"
	if req.Window != base || req.Parent != "tech-discoverer" || req.Cwd != e.j.Worktree || req.Tail != "claude" {
		t.Errorf("request window %q, parent %q, cwd %q, tail %q", req.Window, req.Parent, req.Cwd, req.Tail)
	}
	want := map[string]string{
		"FACTORY_JOB": "demo", "FACTORY_REPO": e.repo, "FACTORY_WINDOW": base,
		"BASH_DEFAULT_TIMEOUT_MS": "2700000", "BASH_MAX_TIMEOUT_MS": "2700000",
	}
	if !reflect.DeepEqual(req.Env, want) {
		t.Errorf("env = %v, want %v", req.Env, want)
	}
	for _, part := range []string{"--allowedTools 'Read,Grep,Glob,Bash", "--disallowedTools 'Edit,Write,Agent'"} {
		if !strings.Contains(req.Command, part) {
			t.Errorf("command lacks %q:\n%s", part, req.Command)
		}
	}
	if want := []string{base}; !reflect.DeepEqual(e.sp.killed, want) {
		t.Errorf("killed %v, want %v: a finished child's window closes", e.sp.killed, want)
	}
}

// A child has the browser only when its role and its parent's role both do.
func TestSpawnBrowserNeedsBoth(t *testing.T) {
	tests := []struct {
		name, parentRole string
		browser          bool
	}{
		{"parent without browser", "tech-discoverer", false},
		{"parent with browser", "builder-general", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSpawnEnv(t, tt.parentRole)
			e.sp.act = e.answer(t, "Done.\n", "0")
			if _, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "builder-general", "Check the page", e.d); err != nil {
				t.Fatal(err)
			}
			if len(e.sp.started) != 1 {
				t.Fatalf("started %d children, want 1", len(e.sp.started))
			}
			if got := strings.Contains(e.sp.started[0].Command, "--mcp-config"); got != tt.browser {
				t.Errorf("browser = %v, want %v:\n%s", got, tt.browser, e.sp.started[0].Command)
			}
		})
	}
}

func TestSpawnCapWaits(t *testing.T) {
	e := newSpawnEnv(t, "tech-discoverer")
	if err := os.WriteFile(filepath.Join(e.repo, ".factory.json"), []byte(`{"maxSubagents": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// One child still runs: a record and no done file.
	running := job.AgentRecord{
		Base: "tech-discoverer.helper-1", Window: "tech-discoverer.helper-1", Role: "helper", Parent: "tech-discoverer",
		Done: filepath.Join(e.paths.DoneDir, "tech-discoverer.helper-1"),
	}
	if err := job.SaveAgentRecord(e.paths.AgentRecord(running.Base), running); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.paths.RunDir, running.Base+".task.md"), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Another parent's child doesn't count.
	other := job.AgentRecord{Base: "designer.helper-1", Window: "designer.helper-1", Role: "helper", Parent: "designer", Done: filepath.Join(e.paths.DoneDir, "designer.helper-1")}
	if err := job.SaveAgentRecord(e.paths.AgentRecord(other.Base), other); err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	e.d.Sleep = func(_ context.Context, d time.Duration) error {
		if len(e.sp.started) > 0 {
			t.Error("slept after the child started; the fake child finishes at once")
		}
		slept = append(slept, d)
		if len(slept) == 2 {
			if err := os.MkdirAll(e.paths.DoneDir, 0o750); err != nil {
				return err
			}
			return os.WriteFile(running.Done, []byte("0\n"), 0o600)
		}
		return nil
	}
	e.sp.act = e.answer(t, "Found it.\n", "0")

	text, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Found it.\n" {
		t.Errorf("text = %q", text)
	}
	if want := []time.Duration{2 * time.Second, 2 * time.Second}; !reflect.DeepEqual(slept, want) {
		t.Errorf("slept %v, want %v", slept, want)
	}
	if len(e.sp.started) != 1 || e.sp.started[0].Window != "tech-discoverer.helper-2" {
		t.Errorf("started %+v, want one child tech-discoverer.helper-2", e.sp.started)
	}
}

func TestSpawnFailures(t *testing.T) {
	const window = "tech-discoverer.helper-1"
	tests := []struct {
		name       string
		text, code string // text "-" writes no output; code "" writes no done file
		want       string
		killed     []string
	}{
		{"non-zero exit", "Partial.\n", "3", window + " exited with code 3", nil},
		{"no output", "-", "0", window + " wrote no output", nil},
		{"empty output", " \n", "0", window + " wrote no output", nil},
		// helper is tier medium: 30 min by default.
		{"timeout", "-", "", window + " timed out after 30 min", []string{window}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSpawnEnv(t, "tech-discoverer")
			if tt.code != "" {
				e.sp.act = e.answer(t, tt.text, tt.code)
			}
			_, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if !reflect.DeepEqual(e.sp.killed, tt.killed) {
				t.Errorf("killed %v, want %v", e.sp.killed, tt.killed)
			}
			// A killed child must never count toward the cap again.
			if _, err := os.Stat(filepath.Join(e.paths.DoneDir, window)); err != nil {
				t.Errorf("no done file after the child ended: %v", err)
			}
		})
	}
}

// A child that died without its done file, its spawn gone too, never holds
// the cap: it doesn't count, and gets a done file so it never counts again.
func TestSpawnCapSkipsDeadChildren(t *testing.T) {
	e := newSpawnEnv(t, "tech-discoverer")
	if err := os.WriteFile(filepath.Join(e.repo, ".factory.json"), []byte(`{"maxSubagents": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dead := job.AgentRecord{
		Base: "tech-discoverer.helper-1", Window: "tech-discoverer.helper-1", Role: "helper", Parent: "tech-discoverer",
		Done: filepath.Join(e.paths.DoneDir, "tech-discoverer.helper-1"),
	}
	if err := job.SaveAgentRecord(e.paths.AgentRecord(dead.Base), dead); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.paths.RunDir, dead.Base+".task.md"), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.sp.dead = map[string]bool{dead.Window: true}
	e.d.Sleep = func(context.Context, time.Duration) error { return errors.New("slept: a dead child held the cap") }
	e.sp.act = e.answer(t, "Found it.\n", "0")

	if _, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d); err != nil {
		t.Fatal(err)
	}
	if len(e.sp.started) != 1 || e.sp.started[0].Window != "tech-discoverer.helper-2" {
		t.Errorf("started %+v, want one child tech-discoverer.helper-2", e.sp.started)
	}
	if code, ok := proc.ReadExitCode(dead.Done); !ok || code != 124 {
		t.Errorf("dead child's done file = %d, %v; want 124", code, ok)
	}
}

// A child window that vanishes without its done file ends the wait.
func TestSpawnChildGone(t *testing.T) {
	const window = "tech-discoverer.helper-1"
	e := newSpawnEnv(t, "tech-discoverer")
	e.sp.act = func(proc.SpawnRequest) {
		e.sp.mu.Lock()
		e.sp.dead = map[string]bool{window: true}
		e.sp.mu.Unlock()
	}
	_, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
	if want := window + " closed before it finished"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if code, ok := proc.ReadExitCode(filepath.Join(e.paths.DoneDir, window)); !ok || code != 124 {
		t.Errorf("done file = %d, %v; want 124", code, ok)
	}
}

// A spawn stopped while it waits takes its child with it.
func TestSpawnCancelledKillsChild(t *testing.T) {
	const window = "tech-discoverer.helper-1"
	e := newSpawnEnv(t, "tech-discoverer")
	e.d.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	_, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if want := []string{window}; !reflect.DeepEqual(e.sp.killed, want) {
		t.Errorf("killed %v, want %v", e.sp.killed, want)
	}
	if code, ok := proc.ReadExitCode(filepath.Join(e.paths.DoneDir, window)); !ok || code != 124 {
		t.Errorf("done file = %d, %v; want 124", code, ok)
	}
}

// The spawn line is logged only for a child that started.
func TestSpawnFailedStartLogsNothing(t *testing.T) {
	e := newSpawnEnv(t, "tech-discoverer")
	e.d.Spawner = failingStart{&attachSpawner{}}
	if _, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d); err == nil {
		t.Fatal("no error from a failed start")
	}
	if data, _ := os.ReadFile(e.paths.ActivityLog); strings.Contains(string(data), "spawn ") {
		t.Errorf("activity.log has a spawn line for a child that never started:\n%s", data)
	}
	if _, err := os.Stat(e.paths.AgentRecord("tech-discoverer.helper-1")); !os.IsNotExist(err) {
		t.Errorf("record of a child that never started: %v", err)
	}
}

// A human attached to the child (factory attach <job> <child>) killed its
// window on purpose: the parent's wait neither sees it gone nor counts the
// time, and takes the output the human's TUI leaves.
func TestSpawnAttachedChildPausesWait(t *testing.T) {
	const window = "tech-discoverer.helper-1"
	e := newSpawnEnv(t, "tech-discoverer")
	marker := e.paths.Attached(window)
	e.sp.act = func(proc.SpawnRequest) {
		if err := os.WriteFile(marker, []byte("token"), 0o600); err != nil {
			t.Error(err)
		}
		e.sp.mu.Lock()
		e.sp.dead = map[string]bool{window: true}
		e.sp.mu.Unlock()
	}
	now, sleeps := time.Now(), 0
	e.d.Now = func() time.Time { return now }
	e.d.Sleep = func(context.Context, time.Duration) error {
		// helper times out after 30 min; the human takes 50.
		now = now.Add(10 * time.Minute)
		if sleeps++; sleeps == 5 {
			e.answer(t, "Found it by hand.\n", "0")(proc.SpawnRequest{Window: window, DoneFile: filepath.Join(e.paths.DoneDir, window)})
			if err := os.Remove(marker); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	text, err := Spawn(t.Context(), e.repo, "demo", "tech-discoverer", "helper", "Where is the router?", e.d)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Found it by hand.\n" {
		t.Errorf("text = %q", text)
	}
	if sleeps != 5 {
		t.Errorf("slept %d times, want 5", sleeps)
	}
}

// running counts an attached child, dead window and all, and never ends it.
func TestRunningCountsAttachedChild(t *testing.T) {
	e := newSpawnEnv(t, "tech-discoverer")
	child := job.AgentRecord{
		Base: "tech-discoverer.helper-1", Window: "tech-discoverer.helper-1", Role: "helper", Parent: "tech-discoverer",
		Done: filepath.Join(e.paths.DoneDir, "tech-discoverer.helper-1"),
	}
	if err := job.SaveAgentRecord(e.paths.AgentRecord(child.Base), child); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.paths.Attached(child.Base), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := running(e.paths, "tech-discoverer", func(string) bool { return false }); n != 1 {
		t.Errorf("running = %d, want 1", n)
	}
	if _, err := os.Stat(child.Done); !os.IsNotExist(err) {
		t.Errorf("an attached child got a done file: %v", err)
	}
}
