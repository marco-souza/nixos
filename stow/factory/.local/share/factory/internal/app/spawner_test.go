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

	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

// whoamiRunner answers `rex whoami` with code, or fails to start it when
// start is set, and records every call.
type whoamiRunner struct {
	code  int
	start error
	mu    sync.Mutex
	calls [][]string
}

func (r *whoamiRunner) Run(_ context.Context, argv []string, _ proc.Opts) (proc.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, argv)
	if r.start != nil {
		return proc.Result{}, r.start
	}
	return proc.Result{Code: r.code, Combined: "no server\nsecond line"}, nil
}

func TestChooseSpawner(t *testing.T) {
	notInstalled := errors.New("run rex: not found")
	tests := []struct {
		name    string
		want    string
		runner  *whoamiRunner
		kind    string
		errPart string
	}{
		{"auto, rex up", "auto", &whoamiRunner{}, "rex", ""},
		{"auto, rex down", "auto", &whoamiRunner{code: 1}, "process", ""},
		{"auto, rex not installed", "auto", &whoamiRunner{start: notInstalled}, "process", ""},
		{"rex, rex up", "rex", &whoamiRunner{}, "rex", ""},
		{"rex, rex down", "rex", &whoamiRunner{code: 1}, "", `spawner is "rex" but rex is not reachable: rex whoami --json failed`},
		{"rex, rex not installed", "rex", &whoamiRunner{start: notInstalled}, "", `spawner is "rex" but rex is not reachable: run rex: not found`},
		{"process, rex up", "process", &whoamiRunner{}, "process", ""},
		{"process, rex down", "process", &whoamiRunner{code: 1}, "process", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := chooseSpawner(t.Context(), tt.want, tt.runner)
			if tt.errPart != "" {
				var ce *machine.CommandError
				if !errors.As(err, &ce) || !strings.Contains(ce.Msg, tt.errPart) || strings.Contains(ce.Msg, "\n") {
					t.Fatalf("err = %v, want a CommandError with %q on one line", err, tt.errPart)
				}
				return
			}
			if err != nil || got != tt.kind {
				t.Fatalf("got %q, %v; want %q", got, err, tt.kind)
			}
			if tt.want == "process" && len(tt.runner.calls) != 0 {
				t.Errorf("process must not ask rex, ran %v", tt.runner.calls)
			}
			// auto must never start a rex server: no server means process.
			if want := []string{"rex", "whoami", "--json", "--autostart=false"}; tt.want == "auto" && !reflect.DeepEqual(tt.runner.calls, [][]string{want}) {
				t.Errorf("auto ran %v, want %v", tt.runner.calls, want)
			}
		})
	}
}

// recordingRunner records the rex calls of a RexSpawner.
type recordingRunner struct {
	mu    sync.Mutex
	calls [][]string
}

func (r *recordingRunner) Run(_ context.Context, argv []string, _ proc.Opts) (proc.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, argv)
	return proc.Result{}, nil
}

// A job keeps the spawner it was created with, whatever rex does later.
func TestMixedSpawnerUsesStored(t *testing.T) {
	repo := t.TempDir()
	save := func(id, spawner string) {
		t.Helper()
		paths := job.NewPaths(repo, id)
		if err := os.MkdirAll(paths.JobDir, 0o750); err != nil {
			t.Fatal(err)
		}
		j := job.New(job.NewArgs{ID: id, Repo: repo, Now: time.Now()})
		j.Spawner = spawner
		if err := job.Save(paths.JobFile, &j, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	save("old", "process")
	save("new", "rex")

	exec := &recordingRunner{} // every rex call succeeds: rex is up
	s := proc.JobSpawner{Repo: repo, Process: proc.ProcessSpawner{Repo: repo}, Rex: proc.RexSpawner{Repo: repo, Exec: exec}}

	// A rex block file with a live-looking block: only the rex spawner reads it.
	runDir := job.NewPaths(repo, "old").RunDir
	if err := os.MkdirAll(runDir, 0o750); err != nil {
		t.Fatal(err)
	}
	blk := filepath.Join(runDir, "builder-1.block")
	if err := os.WriteFile(blk, []byte(`{"block":"block:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(job.NewPaths(repo, "old").RexSession(), []byte("session-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if s.IsAlive("old", "builder-1") {
		t.Error("a process job asked rex")
	}
	if len(exec.calls) != 0 {
		t.Fatalf("a process job ran rex: %v", exec.calls)
	}

	// The same files under a rex job go through rex.
	rexRun := job.NewPaths(repo, "new").RunDir
	if err := os.MkdirAll(rexRun, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rexRun, "builder-1.block"), []byte(`{"block":"block:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(job.NewPaths(repo, "new").RexSession(), []byte("session-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.IsAlive("new", "builder-1") {
		t.Error("a rex job did not ask rex")
	}
	want := [][]string{{"rex", "block", "inspect", "-s", "session-1", "block:1", "--json"}}
	if !reflect.DeepEqual(exec.calls, want) {
		t.Errorf("rex calls = %v, want %v", exec.calls, want)
	}
}
