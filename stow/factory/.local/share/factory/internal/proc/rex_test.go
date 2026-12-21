//go:build unix

package proc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

type rexFake struct {
	calls [][]string
	run   func([]string) Result
}

func (f *rexFake) Run(_ context.Context, argv []string, _ Opts) (Result, error) {
	f.calls = append(f.calls, append([]string(nil), argv...))
	if f.run != nil {
		return f.run(argv), nil
	}
	return Result{}, nil
}

func TestRexStartReconcilesAnUncertainLaunch(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	for _, dir := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p.RexSession(), []byte("session:s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexBlock("console"), []byte(`{"block":"block:c0","label":"console"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var views int
	fake := &rexFake{}
	fake.run = func(argv []string) Result {
		joined := strings.Join(argv, " ")
		switch {
		case strings.Contains(joined, "session inspect"):
			return Result{}
		case strings.Contains(joined, "session.view"):
			views++
			windows := "[]"
			if views > 1 {
				windows = `[{"label":"job","layers":[{"blocks":[{"block_id":"block:c0","label":"console"},{"block_id":"block:b1","label":"builder-general-1"}]}]}]`
			}
			return Result{Stdout: `{"windows":` + windows + `}`}
		case strings.Contains(joined, "rex split"):
			return Result{Code: 1, Stderr: "connection lost after launch"}
		case strings.Contains(joined, "block inspect"):
			return Result{}
		}
		return Result{}
	}
	s := RexSpawner{Repo: repo, Self: "factory", Exec: fake}
	req := SpawnRequest{
		JobID: "j", Window: "builder-general-1", Cwd: repo, Command: "echo ready",
		ScriptFile: filepath.Join(p.RunDir, "builder-general-1.sh"),
		LogFile:    filepath.Join(p.LogsDir, "builder-general-1.log"),
		DoneFile:   filepath.Join(p.DoneDir, "builder-general-1"),
	}
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if views != 2 {
		t.Fatalf("session view calls = %d, want 2 to reconcile the lost reply", views)
	}
	var launches int
	for _, call := range fake.calls {
		if strings.Contains(strings.Join(call, " "), "rex split") {
			launches++
		}
	}
	if launches != 1 {
		t.Fatalf("launch attempts = %d, want 1", launches)
	}
	ref, ok := s.readBlock("j", req.Window)
	if !ok || ref.Block != "block:b1" || ref.Done != req.DoneFile {
		t.Fatalf("saved Rex block = %+v, %v", ref, ok)
	}
	if !s.IsAlive("j", req.Window) {
		t.Fatal("live block was reported dead")
	}
	if err := os.WriteFile(req.DoneFile, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.IsAlive("j", req.Window) {
		t.Fatal("completed block was reported alive")
	}
}

func TestRexPausedRequiresConfirmedMissingJobWindow(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	if err := os.MkdirAll(p.RunDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexSession(), []byte("session:s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexBlock("console"), []byte(`{"block":"block:c1","window":"window:j1","label":"factory-console"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &rexFake{run: func(argv []string) Result {
		if strings.Contains(strings.Join(argv, " "), "session.view") {
			return Result{Stdout: `{"windows":[]}`}
		}
		return Result{}
	}}
	s := RexSpawner{Repo: repo, Exec: fake}
	if !s.Paused("j") {
		t.Fatal("confirmed missing job window was not reported paused")
	}
	fake.run = func(argv []string) Result {
		if strings.Contains(strings.Join(argv, " "), "session.view") {
			return Result{Code: 1, Stderr: "server unavailable"}
		}
		return Result{}
	}
	if s.Paused("j") {
		t.Fatal("Rex connection error was treated as confirmed closure")
	}
}

func TestRexUncertainLaunchRemainsPendingAndAlive(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	for _, dir := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p.RexSession(), []byte("session:s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexBlock("console"), []byte(`{"block":"block:c0","window":"window:w0","label":"factory-console"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	views := 0
	fake := &rexFake{run: func(argv []string) Result {
		joined := strings.Join(argv, " ")
		switch {
		case strings.Contains(joined, "session inspect"), strings.Contains(joined, "block inspect"), strings.Contains(joined, "set_block_label"):
			return Result{}
		case strings.Contains(joined, "session.view"):
			views++
			if views == 1 {
				return Result{Stdout: `{"windows":[]}`}
			}
			return Result{Code: 1, Stderr: "server unavailable"}
		case strings.Contains(joined, "rex split"):
			return Result{Code: 1, Stderr: "connection lost after launch"}
		}
		return Result{}
	}}
	s := RexSpawner{Repo: repo, Self: "factory", Exec: fake}
	req := SpawnRequest{JobID: "j", Window: "builder-1", Cwd: repo, Command: "true", ScriptFile: filepath.Join(p.RunDir, "a.sh"), LogFile: filepath.Join(p.LogsDir, "a.log"), DoneFile: filepath.Join(p.DoneDir, "a")}
	if err := s.Start(context.Background(), req); err == nil {
		t.Fatal("uncertain Rex launch returned success without a resource ID")
	}
	ref, ok := s.readBlock("j", req.Window)
	if !ok || !ref.Pending {
		t.Fatalf("uncertain launch intent was not retained: %+v", ref)
	}
	if !s.IsAlive("j", req.Window) {
		t.Fatal("uncertain launch was treated as confirmed closure")
	}
	var launches int
	for _, call := range fake.calls {
		if strings.Contains(strings.Join(call, " "), "rex split") {
			launches++
		}
	}
	if launches != 1 {
		t.Fatalf("launch attempts = %d, want 1", launches)
	}
}

func TestRexIsAliveTreatsConnectionFailureAsUnknown(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	if err := os.MkdirAll(p.RunDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexSession(), []byte("session:s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.RexBlock("worker"), []byte(`{"block":"block:b1","label":"worker"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &rexFake{run: func([]string) Result { return Result{Code: 1, Stderr: "server unavailable"} }}
	s := RexSpawner{Repo: repo, Exec: fake}
	if !s.IsAlive("j", "worker") {
		t.Fatal("an unavailable Rex server must not look like a confirmed block closure")
	}
}

func TestJobSpawnerUsesRexOnlyForNewRexJobs(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	if err := os.MkdirAll(p.JobDir, 0o750); err != nil {
		t.Fatal(err)
	}
	j := job.Job{Version: job.Version, ID: "j", Spawner: "rex"}
	if err := job.Save(p.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	fake := &rexFake{}
	process := ProcessSpawner{Repo: repo}
	s := JobSpawner{Repo: repo, Process: process, Rex: RexSpawner{Repo: repo, Exec: fake}}
	spawner, err := s.pick("j")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := spawner.(RexSpawner); !ok {
		t.Fatal("new Rex job did not select RexSpawner")
	}
	j.Spawner = ""
	if err := job.Save(p.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	spawner, err = s.pick("j")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := spawner.(ProcessSpawner); !ok {
		t.Fatal("existing v3 job did not retain process spawner")
	}
}

func TestJobSpawnerDoesNotHideCorruptJobByFallingBackToProcess(t *testing.T) {
	repo := t.TempDir()
	p := job.NewPaths(repo, "broken")
	if err := os.MkdirAll(p.JobDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.JobFile, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := JobSpawner{Repo: repo, Process: ProcessSpawner{Repo: repo}, Rex: RexSpawner{Repo: repo}}
	if err := s.Start(context.Background(), SpawnRequest{JobID: "broken"}); err == nil {
		t.Fatal("corrupt job silently selected a process worker")
	}
	if !s.IsAlive("broken", "worker") {
		t.Fatal("unknown liveness must be treated as alive to prevent duplicate launch")
	}
}

func TestRexRealSmoke(t *testing.T) {
	if os.Getenv("FACTORY_REX_SMOKE") != "1" {
		t.Skip("set FACTORY_REX_SMOKE=1 to exercise the real Rex app")
	}
	repo := t.TempDir()
	id := "rex-smoke-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	p := job.NewPaths(repo, id)
	for _, dir := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	s := RexSpawner{Repo: repo, Self: "factory", Exec: RealRunner{}}
	defer func() { _ = s.CloseJob(id) }()
	req := SpawnRequest{
		JobID:  id,
		Window: "smoke-worker", Cwd: repo, Command: "bash -c 'echo rex-smoke; sleep 1'",
		ScriptFile: filepath.Join(p.RunDir, "smoke-worker.sh"),
		LogFile:    filepath.Join(p.LogsDir, "smoke-worker.log"),
		DoneFile:   filepath.Join(p.DoneDir, "smoke-worker"),
	}
	if err := s.Start(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := ReadExitCode(req.DoneFile); ok {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, ok := ReadExitCode(req.DoneFile); !ok {
		t.Fatal("Rex worker did not write its done file")
	}
	log, err := os.ReadFile(req.LogFile)
	if err != nil || !strings.Contains(string(log), "rex-smoke") {
		t.Fatalf("live worker log = %q, err = %v", log, err)
	}
	ref, ok := s.readBlock(req.JobID, req.Window)
	if !ok || ref.Block == "" {
		t.Fatalf("Rex resource ID was not persisted: %+v", ref)
	}
	sid, _ := s.session(req.JobID)
	view, err := s.view(t.Context(), sid)
	if err != nil || len(view.Windows) != 1 || len(view.Windows[0].Layers[0].Blocks) < 2 {
		t.Fatalf("console and worker are not in one job tab: %+v, %v", view, err)
	}
	closeArgs := []string{"rex", "window", "close", "--session", sid, view.Windows[0].ID}
	closed, err := s.Exec.Run(t.Context(), closeArgs, Opts{Dir: repo})
	if err != nil || closed.Code != 0 {
		t.Fatalf("close the job tab: %+v, %v", closed, err)
	}
	if !s.Paused(req.JobID) {
		t.Fatal("confirmed job-window closure was not reported paused")
	}
	resumed := filepath.Join(repo, "resumed")
	cmd := "printf resumed > " + Shq(resumed)
	if err := s.RespawnDriver(req.JobID, repo, cmd); err != nil {
		t.Fatalf("reopen job session: %v", err)
	}
	resumeDeadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(resumeDeadline) {
		if _, err := os.Stat(resumed); err == nil {
			if s.Paused(req.JobID) {
				t.Fatal("reopened job window is still marked paused")
			}
			sid, _ := s.session(req.JobID)
			view, err := s.view(t.Context(), sid)
			if err != nil || len(view.Windows) != 1 || len(view.Windows[0].Layers[0].Blocks) < 2 {
				t.Fatalf("reopened driver is not in the job tab: %+v, %v", view, err)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("reopened Rex driver did not run")
}

func TestRexSessionViewFixture(t *testing.T) {
	var view rexSessionView
	text := `{"windows":[{"window_id":"window:j1","label":"job","layers":[{"blocks":[{"block_id":"block:d1","label":"console"}]}]}]}`
	if err := json.Unmarshal([]byte(text), &view); err != nil || len(view.Windows) != 1 || view.Windows[0].ID != "window:j1" || view.Windows[0].Label != "job" || view.Windows[0].Layers[0].Blocks[0].ID != "block:d1" || view.Windows[0].Layers[0].Blocks[0].Label != "console" {
		t.Fatalf("decode session view: %+v, %v", view, err)
	}
}
