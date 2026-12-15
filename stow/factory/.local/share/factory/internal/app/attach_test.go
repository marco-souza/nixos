package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	factory "github.com/marco-souza/nixos/stow/factory"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

const attachSession = "11111111-2222-4333-8444-555555555555"

// attachSpawner is a spawner whose agent is alive until killed. Start
// records the request and runs act, standing in for the human in the tab.
type attachSpawner struct {
	proc.InlineSpawner
	alive   bool
	killed  []string
	started []proc.SpawnRequest
	drivers int
	act     func(req proc.SpawnRequest)
}

func (s *attachSpawner) Start(_ context.Context, req proc.SpawnRequest) error {
	s.started = append(s.started, req)
	if s.act != nil {
		s.act(req)
	}
	return nil
}

func (s *attachSpawner) IsAlive(string, string) bool { return s.alive }

func (s *attachSpawner) Kill(_, window string) {
	s.killed = append(s.killed, window)
	s.alive = false
}

func (s *attachSpawner) RespawnDriver(string, string, string) error { s.drivers++; return nil }

// tty records the RunTTY calls.
type tty struct {
	calls [][]string
	dirs  []string
	act   func(argv []string)
}

func (r *tty) run(_ context.Context, argv []string, dir string) (int, error) {
	r.calls = append(r.calls, argv)
	r.dirs = append(r.dirs, dir)
	if r.act != nil {
		r.act(argv)
	}
	return 0, nil
}

type attachEnv struct {
	repo  string
	paths job.Paths
	rec   job.AgentRecord
	sp    *attachSpawner
	tty   *tty
	d     deps.Deps
	log   []string
	// token is what the marker held while the TUI ran.
	token string
}

var tokenRE = regexp.MustCompile(`^[0-9a-f]{16,}$`)

// newAttachEnv is a job stopped in needs-human after a failed build, with
// two builder records; the newer, builder-general-2, got stuck.
func newAttachEnv(t *testing.T, spawner string) *attachEnv {
	t.Helper()
	repo := t.TempDir()
	j := job.New(job.NewArgs{ID: "demo", Branch: "feature/demo", Base: "main", Feature: "Demo", Repo: repo, Harness: "claude", Now: time.Now()})
	j.Stage = job.StageNeedsHuman
	j.WaitingFor = job.WaitFailure
	j.ResumeStage = job.StageBuild
	j.Spawner = spawner
	j.Worktree = t.TempDir()
	paths := job.NewPaths(repo, j.ID)
	if err := job.Save(paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{paths.RunDir, paths.DoneDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	record := func(base string) job.AgentRecord {
		b := filepath.Join(paths.RunDir, base)
		return job.AgentRecord{
			Base: base, Window: base, Role: "builder-general", SessionID: attachSession, Harness: "claude",
			Kind: "build", Output: filepath.Join(paths.JobDir, "build.md"), Assignment: "Task T1",
			System: b + ".system.md", Task: b + ".task.md", Script: b + ".sh",
			Log: filepath.Join(paths.LogsDir, base+".log"), Done: filepath.Join(paths.DoneDir, base), Cwd: j.Worktree,
		}
	}
	old := record("builder-general")
	old.SessionID = "old-session"
	if err := job.SaveAgentRecord(paths.AgentRecord(old.Base), old); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(paths.AgentRecord(old.Base), past, past); err != nil {
		t.Fatal(err)
	}
	rec := record("builder-general-2")
	if err := job.SaveAgentRecord(paths.AgentRecord(rec.Base), rec); err != nil {
		t.Fatal(err)
	}
	e := &attachEnv{repo: repo, paths: paths, rec: rec, sp: &attachSpawner{}, tty: &tty{}}
	e.d = deps.Deps{
		Spawner: e.sp, RunTTY: e.tty.run, Roles: factory.Roles, Self: "factory", Now: time.Now,
		Sleep: func(context.Context, time.Duration) error { return nil },
		Log:   func(line string) { e.log = append(e.log, line) },
	}
	return e
}

// human is what the human does in the TUI: write output, or no output when
// it is "".
func (e *attachEnv) human(t *testing.T, output string) {
	t.Helper()
	token, err := os.ReadFile(e.paths.Attached(e.rec.Base))
	if err != nil || !tokenRE.Match(token) {
		t.Errorf("attached marker while the TUI runs = %q, %v; want a token", token, err)
	}
	e.token = string(token)
	if _, err := os.Stat(e.rec.Done); !os.IsNotExist(err) {
		t.Errorf("stale done file while the TUI runs: %v", err)
	}
	if output != "" {
		if err := os.WriteFile(e.rec.Output, []byte(output), 0o600); err != nil {
			t.Error(err)
		}
	}
	if err := os.WriteFile(e.rec.Done, []byte("0\n"), 0o600); err != nil {
		t.Error(err)
	}
}

func loadJob(t *testing.T, e *attachEnv) job.Job {
	t.Helper()
	j, err := job.Load(e.paths.JobFile)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestAttachNeedsHumanSettles(t *testing.T) {
	e := newAttachEnv(t, "")
	e.sp.alive = true
	if err := os.WriteFile(e.rec.Done, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.tty.act = func([]string) { e.human(t, "STATUS: READY\n") }

	res, err := Attach(t.Context(), e.repo, "demo", "", e.d, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := (AttachResult{Window: "builder-general-2", Settled: true}); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if want := []string{Ok("attached to builder-general-2")}; !reflect.DeepEqual(e.log, want) {
		t.Errorf("log = %q, want %q", e.log, want)
	}
	if want := []string{"builder-general-2"}; !reflect.DeepEqual(e.sp.killed, want) {
		t.Errorf("killed %v, want %v", e.sp.killed, want)
	}
	script := e.rec.Script + ".attach.sh"
	if want := [][]string{{"bash", script}}; !reflect.DeepEqual(e.tty.calls, want) {
		t.Errorf("RunTTY calls = %v, want %v", e.tty.calls, want)
	}
	if want := []string{e.rec.Cwd}; !reflect.DeepEqual(e.tty.dirs, want) {
		t.Errorf("RunTTY dirs = %v, want %v", e.tty.dirs, want)
	}
	text, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		"claude --resume " + attachSession + " ",
		"echo \"$status\" > '" + e.rec.Done + "'\n[ \"$(cat '" + e.paths.Attached(e.rec.Base) + "' 2>/dev/null)\" = '" + e.token + "' ] && rm -f '" + e.paths.Attached(e.rec.Base) + "'\n",
	} {
		if !strings.Contains(string(text), part) {
			t.Errorf("attach script lacks %q:\n%s", part, text)
		}
	}
	if strings.Contains(string(text), "claude -p ") || strings.Contains(string(text), "| tee") {
		t.Errorf("attach script is not interactive:\n%s", text)
	}
	if len(e.sp.started) != 0 {
		t.Errorf("tty attach started a tab: %+v", e.sp.started)
	}
	j := loadJob(t, e)
	decision := e.paths.Decision(1)
	if j.Stage != job.StageBuild || j.ResumeWith != decision || !reflect.DeepEqual(j.Decisions, []string{decision}) {
		t.Errorf("job: stage %s, resumeWith %q, decisions %v; want build, %q, [%s]", j.Stage, j.ResumeWith, j.Decisions, decision, decision)
	}
	data, err := os.ReadFile(decision)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# Decision for demo\n\nSettled by hand in factory attach builder-general-2.\n"; string(data) != want {
		t.Errorf("decision = %q, want %q", data, want)
	}
	if e.sp.drivers != 1 {
		t.Errorf("driver restarted %d times, want 1", e.sp.drivers)
	}
	if _, err := os.Stat(e.paths.Attached(e.rec.Base)); !os.IsNotExist(err) {
		t.Errorf("attached marker left behind: %v", err)
	}
}

func TestAttachStillFailing(t *testing.T) {
	tests := []struct {
		name, output, problem string
	}{
		{"blocked", "STATUS: BLOCKED\n", "build.md: still BLOCKED"},
		{"bad output", "done\n", `build.md: first line must be "STATUS: READY" or "STATUS: BLOCKED"`},
		{"no output", "", "no output at build.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAttachEnv(t, "")
			before := loadJob(t, e)
			e.tty.act = func([]string) { e.human(t, tt.output) }
			res, err := Attach(t.Context(), e.repo, "demo", "builder-general-2", e.d, true)
			if err != nil {
				t.Fatal(err)
			}
			if want := (AttachResult{Window: "builder-general-2", Problem: tt.problem}); res != want {
				t.Errorf("result = %+v, want %+v", res, want)
			}
			// A failed agent's kept-open rex tab is closed, not orphaned.
			if want := []string{"builder-general-2"}; !reflect.DeepEqual(e.sp.killed, want) {
				t.Errorf("killed %v, want %v", e.sp.killed, want)
			}
			if after := loadJob(t, e); after.Stage != before.Stage || len(after.Decisions) != 0 || after.ResumeWith != "" {
				t.Errorf("job changed: stage %s, decisions %v, resumeWith %q", after.Stage, after.Decisions, after.ResumeWith)
			}
			if _, err := os.Stat(e.paths.Decision(1)); !os.IsNotExist(err) {
				t.Errorf("decision file written: %v", err)
			}
			if e.sp.drivers != 0 {
				t.Error("driver restarted")
			}
			if _, err := os.Stat(e.paths.Attached(e.rec.Base)); !os.IsNotExist(err) {
				t.Errorf("attached marker left behind: %v", err)
			}
		})
	}
}

func TestAttachEscalationDoesNotSettle(t *testing.T) {
	e := newAttachEnv(t, "")
	j := loadJob(t, e)
	j.WaitingFor = job.WaitEscalation
	if err := job.Save(e.paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.tty.act = func([]string) { e.human(t, "STATUS: READY\n") }
	res, err := Attach(t.Context(), e.repo, "demo", "", e.d, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := (AttachResult{Window: "builder-general-2"}); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	after := loadJob(t, e)
	if after.Stage != job.StageNeedsHuman || after.WaitingFor != job.WaitEscalation || len(after.Decisions) != 0 || after.ResumeWith != "" {
		t.Errorf("job changed: stage %s, waiting %s, decisions %v, resumeWith %q", after.Stage, after.WaitingFor, after.Decisions, after.ResumeWith)
	}
	if _, err := os.Stat(e.paths.Decision(1)); !os.IsNotExist(err) {
		t.Errorf("decision file written: %v", err)
	}
	if e.sp.drivers != 0 {
		t.Error("driver restarted")
	}
}

func TestAttachRexOpensTabAndWaits(t *testing.T) {
	e := newAttachEnv(t, "rex")
	// The job is running: the driver, not attach, checks the output.
	j := loadJob(t, e)
	j.Stage = job.StageBuild
	if err := job.Save(e.paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.sp.act = func(proc.SpawnRequest) { e.human(t, "STATUS: READY\n") }
	res, err := Attach(t.Context(), e.repo, "demo", "builder-general-2", e.d, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := (AttachResult{Window: "builder-general-2"}); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if len(e.tty.calls) != 0 {
		t.Errorf("rex attach ran in this terminal: %v", e.tty.calls)
	}
	if len(e.sp.started) != 1 {
		t.Fatalf("started %d tabs, want 1", len(e.sp.started))
	}
	got := e.sp.started[0]
	if !got.Interactive || got.JobID != "demo" || got.Window != "builder-general-2" || got.Cwd != e.rec.Cwd ||
		got.ScriptFile != e.rec.Script+".attach.sh" || got.DoneFile != e.rec.Done || !strings.HasPrefix(got.Command, "claude --resume "+attachSession) ||
		got.Marker != e.paths.Attached(e.rec.Base) || got.MarkerToken != e.token || got.Env["BASH_MAX_TIMEOUT_MS"] != "2700000" {
		t.Errorf("request = %+v", got)
	}
	if e.sp.drivers != 0 || len(loadJob(t, e).Decisions) != 0 {
		t.Error("a running job was unblocked")
	}
	if _, err := os.Stat(e.paths.Attached(e.rec.Base)); !os.IsNotExist(err) {
		t.Errorf("attached marker left behind: %v", err)
	}
}

func TestAttachStoppedWaitKeepsMarker(t *testing.T) {
	e := newAttachEnv(t, "rex")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The tab opens and keeps running; then the wait is stopped.
	e.sp.act = func(proc.SpawnRequest) {
		e.sp.alive = true
		cancel()
	}
	e.d.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	_, err := Attach(ctx, e.repo, "demo", "", e.d, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	// The TUI still runs: its run script removes the marker when it exits.
	if _, err := os.Stat(e.paths.Attached(e.rec.Base)); err != nil {
		t.Errorf("marker removed while the TUI runs: %v", err)
	}
	if e.sp.drivers != 0 || len(loadJob(t, e).Decisions) != 0 {
		t.Error("a stopped wait settled the job")
	}
}

func TestAttachLeavesNewerMarker(t *testing.T) {
	e := newAttachEnv(t, "")
	// A second attach took over while this TUI ran.
	e.tty.act = func([]string) {
		e.human(t, "STATUS: BLOCKED\n")
		if err := os.WriteFile(e.paths.Attached(e.rec.Base), []byte("newer"), 0o600); err != nil {
			t.Error(err)
		}
	}
	if _, err := Attach(t.Context(), e.repo, "demo", "", e.d, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(e.paths.Attached(e.rec.Base)); err != nil || string(data) != "newer" {
		t.Errorf("newer marker = %q, %v; want it untouched", data, err)
	}
}

func TestAttachFailedStartRemovesMarker(t *testing.T) {
	e := newAttachEnv(t, "rex")
	e.d.Spawner = failingStart{e.sp}
	if _, err := Attach(t.Context(), e.repo, "demo", "", e.d, false); err == nil {
		t.Fatal("want the start error")
	}
	if _, err := os.Stat(e.paths.Attached(e.rec.Base)); !os.IsNotExist(err) {
		t.Errorf("marker left behind after a failed start: %v", err)
	}
}

// failingStart cannot open a tab.
type failingStart struct{ *attachSpawner }

func (failingStart) Start(context.Context, proc.SpawnRequest) error { return errors.New("no rex") }

func TestAttachNoSession(t *testing.T) {
	tests := []struct {
		name, window, msg string
		mutate            func(e *attachEnv)
	}{
		{"no agents", "", "demo has no agent to attach to", func(e *attachEnv) {
			files, _ := filepath.Glob(filepath.Join(e.paths.RunDir, "*.agent.json"))
			for _, f := range files {
				_ = os.Remove(f)
			}
		}},
		{"unknown window", "reviewer-code", "demo has no agent reviewer-code", func(*attachEnv) {}},
		{"no session", "", "builder-general-2 has no session to open", func(e *attachEnv) {
			e.rec.SessionID = ""
			if err := job.SaveAgentRecord(e.paths.AgentRecord(e.rec.Base), e.rec); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAttachEnv(t, "")
			tt.mutate(e)
			_, err := Attach(t.Context(), e.repo, "demo", tt.window, e.d, true)
			var ce *machine.CommandError
			if !errors.As(err, &ce) || !strings.Contains(ce.Msg, tt.msg) {
				t.Fatalf("err = %v, want a CommandError with %q", err, tt.msg)
			}
			if len(e.tty.calls) != 0 || len(e.sp.killed) != 0 {
				t.Errorf("acted anyway: tty %v, killed %v", e.tty.calls, e.sp.killed)
			}
			if _, err := os.Stat(e.paths.Attached(e.rec.Base)); !os.IsNotExist(err) {
				t.Errorf("attached marker written: %v", err)
			}
		})
	}
}

// Without a window, attach takes the newest top-level agent, never a
// subagent; a subagent is attached by naming its window.
func TestAttachSkipsSubagentsByDefault(t *testing.T) {
	tests := []struct{ name, window, want string }{
		{"no window", "", "builder-general-2"},
		{"the child's window", "builder-general-2.helper-1", "builder-general-2.helper-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAttachEnv(t, "")
			child := e.rec
			child.Base, child.Window, child.Role, child.Parent = "builder-general-2.helper-1", "builder-general-2.helper-1", "helper", "builder-general-2"
			child.Done = filepath.Join(e.paths.DoneDir, child.Base)
			child.Script = filepath.Join(e.paths.RunDir, child.Base+".sh")
			if err := job.SaveAgentRecord(e.paths.AgentRecord(child.Base), child); err != nil {
				t.Fatal(err)
			}
			// The child is the newest record.
			future := time.Now().Add(time.Hour)
			if err := os.Chtimes(e.paths.AgentRecord(child.Base), future, future); err != nil {
				t.Fatal(err)
			}
			res, err := Attach(t.Context(), e.repo, "demo", tt.window, e.d, true)
			if err != nil {
				t.Fatal(err)
			}
			if res.Window != tt.want {
				t.Errorf("attached to %q, want %q", res.Window, tt.want)
			}
		})
	}
}

// Attach settles only the failure that stopped the job: an output that
// already passed, or a cap, is not that failure.
func TestAttachSettlesOnlyTheStoppingFailure(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, e *attachEnv, j *job.Job)
	}{
		{"trip cap", func(_ *testing.T, _ *attachEnv, j *job.Job) {
			j.CapHit, j.Reason = job.CapTrips, "trip cap (3) reached"
		}},
		{"output already passing", func(t *testing.T, e *attachEnv, _ *job.Job) {
			if err := os.WriteFile(e.rec.Output, []byte("STATUS: READY\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAttachEnv(t, "")
			j := loadJob(t, e)
			tt.mutate(t, e, &j)
			if err := job.Save(e.paths.JobFile, &j, time.Now()); err != nil {
				t.Fatal(err)
			}
			e.tty.act = func([]string) { e.human(t, "STATUS: READY\n") }
			res, err := Attach(t.Context(), e.repo, "demo", "", e.d, true)
			if err != nil {
				t.Fatal(err)
			}
			if want := (AttachResult{Window: "builder-general-2"}); res != want {
				t.Errorf("result = %+v, want %+v", res, want)
			}
			after := loadJob(t, e)
			if after.Stage != job.StageNeedsHuman || after.CapHit != j.CapHit || len(after.Decisions) != 0 || after.ResumeWith != "" {
				t.Errorf("job changed: stage %s, cap %q, decisions %v, resumeWith %q", after.Stage, after.CapHit, after.Decisions, after.ResumeWith)
			}
			if _, err := os.Stat(e.paths.Decision(1)); !os.IsNotExist(err) {
				t.Errorf("decision file written: %v", err)
			}
			if e.sp.drivers != 0 {
				t.Error("driver restarted")
			}
		})
	}
}
