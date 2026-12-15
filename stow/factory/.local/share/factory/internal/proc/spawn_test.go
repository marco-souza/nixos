//go:build unix

package proc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

func until(pred func() bool) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if pred() {
			return true
		}
	}
	return pred()
}

func setup(t *testing.T) (ProcessSpawner, job.Paths) {
	t.Helper()
	repo := testkit.TempRepo(t).Repo
	p := job.NewPaths(repo, "j")
	for _, d := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	return ProcessSpawner{Repo: repo, Self: "factory"}, p
}

func TestAgentRunsInBackgroundAndKillTakesItsTree(t *testing.T) {
	s, p := setup(t)
	err := s.Start(context.Background(), SpawnRequest{
		JobID: "j", Window: "sleeper", Cwd: p.JobDir, Command: "sleep 30",
		ScriptFile: filepath.Join(p.RunDir, "sleeper.sh"), LogFile: filepath.Join(p.LogsDir, "sleeper.log"),
		DoneFile: filepath.Join(p.DoneDir, "sleeper"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsAlive("j", "sleeper") {
		t.Fatal("agent not alive after Start")
	}
	s.KillAgents("j")
	if !until(func() bool { return !s.IsAlive("j", "sleeper") }) {
		t.Fatal("agent still alive after KillAgents")
	}
}

func TestDetachRunsInBackgroundWithItsOutputInTheLog(t *testing.T) {
	s, p := setup(t)
	log := filepath.Join(p.FactoryDir, "new", "start.log") // a folder that doesn't exist yet
	if err := s.Detach([]string{"sh", "-c", `echo "$1 in $(pwd)"; echo oops >&2`, "sh", "hi"}, p.JobDir, log); err != nil {
		t.Fatal(err)
	}
	want := "hi in " + p.JobDir + "\noops\n"
	if !until(func() bool { b, _ := os.ReadFile(log); return string(b) == want }) {
		b, _ := os.ReadFile(log)
		t.Fatalf("log %q, want %q", b, want)
	}
}

func TestQuickAgentLeavesExitCode(t *testing.T) {
	s, p := setup(t)
	done := filepath.Join(p.DoneDir, "quick")
	err := s.Start(context.Background(), SpawnRequest{
		JobID: "j", Window: "quick", Cwd: p.JobDir, Command: "echo hi",
		ScriptFile: filepath.Join(p.RunDir, "quick.sh"), LogFile: filepath.Join(p.LogsDir, "quick.log"), DoneFile: done,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !until(func() bool { _, ok := ReadExitCode(done); return ok }) {
		t.Fatal("no exit code written")
	}
	if code, _ := ReadExitCode(done); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !until(func() bool { return !s.IsAlive("j", "quick") }) {
		t.Error("quick agent still alive")
	}
	if err := os.WriteFile(filepath.Join(p.RunDir, "driver.pid"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.IsAlive("j", "driver") {
		t.Error("junk pid file must not count as alive")
	}
}

func TestWaitForFile(t *testing.T) {
	now := time.Unix(0, 0)
	o := WaitOptions{
		Timeout: 10 * time.Second, Poll: time.Second, Now: func() time.Time { return now },
		Sleep: func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
	}
	n := 0
	if ok, _ := WaitForFile(context.Background(), func() bool { n++; return n == 3 }, o); !ok {
		t.Error("want done")
	}
	if ok, _ := WaitForFile(context.Background(), func() bool { return false }, o); ok {
		t.Error("want timeout")
	}
}

func TestJobSpawnerDispatch(t *testing.T) {
	proc, p := setup(t)
	rr := &rexRunner{answers: map[string]Result{"window new ": {Stdout: `{"block_ids": ["block:7"]}`}}}
	rex := RexSpawner{Repo: proc.Repo, Self: "factory", Exec: rr}
	js := JobSpawner{Repo: proc.Repo, Process: proc, Rex: rex}
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(spawner string) {
		t.Helper()
		j := job.Job{Version: job.Version, ID: "j", Spawner: spawner}
		if err := job.Save(p.JobFile, &j, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	write("rex")
	req := SpawnRequest{
		JobID: "j", Window: "a", Cwd: p.JobDir, Command: "true",
		ScriptFile: filepath.Join(p.RunDir, "a.sh"), LogFile: filepath.Join(p.LogsDir, "a.log"), DoneFile: filepath.Join(p.DoneDir, "a"),
	}
	if err := js.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rr.find("window new ")) != 1 {
		t.Errorf("rex job did not reach rex: %q", rr.calls)
	}
	if _, err := os.Stat(pidFile(p.RunDir, "a")); err == nil {
		t.Error("rex job started a process")
	}

	for _, spawner := range []string{"", "process"} {
		write(spawner)
		rr.calls = nil
		req.Window = "b" + spawner
		req.ScriptFile = filepath.Join(p.RunDir, req.Window+".sh")
		if err := js.Start(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		if len(rr.calls) != 0 {
			t.Errorf("spawner %q reached rex: %q", spawner, rr.calls)
		}
		if _, err := os.Stat(pidFile(p.RunDir, req.Window)); err != nil {
			t.Errorf("spawner %q: no pid file: %v", spawner, err)
		}
	}
	js.KillAgents("j")
}

func TestJobSpawnerMissingJobUsesProcess(t *testing.T) {
	proc, _ := setup(t)
	rr := &rexRunner{}
	js := JobSpawner{Repo: proc.Repo, Process: proc, Rex: RexSpawner{Repo: proc.Repo, Exec: rr}}
	if js.IsAlive("nope", "a") || len(rr.calls) != 0 {
		t.Errorf("missing job: calls = %q", rr.calls)
	}
}

// Killing a window takes its subagents (<window>.*) with it, not a sibling
// whose name only starts the same.
func TestKillTakesSubagents(t *testing.T) {
	s, p := setup(t)
	t.Cleanup(func() { s.KillAgents("j") })
	for _, w := range []string{"a", "a.helper-1", "a-2"} {
		err := s.Start(context.Background(), SpawnRequest{
			JobID: "j", Window: w, Cwd: p.JobDir, Command: "sleep 30",
			ScriptFile: filepath.Join(p.RunDir, w+".sh"), LogFile: filepath.Join(p.LogsDir, w+".log"),
			DoneFile: filepath.Join(p.DoneDir, w),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	s.Kill("j", "a")
	if !until(func() bool { return !s.IsAlive("j", "a") && !s.IsAlive("j", "a.helper-1") }) {
		t.Fatal("a or its subagent still alive after Kill(a)")
	}
	if !s.IsAlive("j", "a-2") {
		t.Error("Kill(a) took a-2")
	}
}
