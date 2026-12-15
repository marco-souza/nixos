//go:build unix

package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	roles "github.com/marco-souza/nixos/stow/factory"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

// liveSpawner starts children that run until killed.
type liveSpawner struct {
	proc.InlineSpawner
	mu     sync.Mutex
	killed []string
}

func (*liveSpawner) Start(context.Context, proc.SpawnRequest) error { return nil }
func (*liveSpawner) IsAlive(string, string) bool                    { return true }
func (s *liveSpawner) Kill(_, window string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.killed = append(s.killed, window)
}

// The harness's Bash tool stops a blocking `factory spawn` with a signal:
// spawn must stop its wait and take the child with it, not die and orphan it.
func TestSpawnSignalKillsChild(t *testing.T) {
	r := testkit.TempRepo(t)
	seedJob(t, r.Repo, func(j *job.Job) { j.Stage, j.Worktree = job.StageTechDiscovery, r.Repo })
	paths := job.NewPaths(r.Repo, "demo")
	parent := job.AgentRecord{
		Base: "tech-discoverer-1", Window: "tech-discoverer", Role: "tech-discoverer", Harness: "claude",
		Cwd: r.Repo, Done: filepath.Join(paths.DoneDir, "tech-discoverer-1"),
	}
	if err := os.MkdirAll(paths.RunDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := job.SaveAgentRecord(paths.AgentRecord(parent.Base), parent); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FACTORY_REPO", r.Repo)
	t.Setenv("FACTORY_JOB", "demo")
	t.Setenv("FACTORY_WINDOW", "tech-discoverer")

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			// The test catches the signal too: a spawn that ignores it must
			// not take the test binary down.
			caught := make(chan os.Signal, 1)
			signal.Notify(caught, sig)
			defer signal.Stop(caught)
			sp := &liveSpawner{}
			old := makeDeps
			t.Cleanup(func() { makeDeps = old })
			sent := false
			makeDeps = func(string, bool) (deps.Deps, error) {
				return deps.Deps{
					Spawner: sp, Roles: roles.Roles, Self: "factory", Now: time.Now, Log: func(string) {},
					Sleep: func(ctx context.Context, _ time.Duration) error {
						if !sent {
							sent = true
							if err := syscall.Kill(os.Getpid(), sig); err != nil {
								return err
							}
						}
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-time.After(5 * time.Second):
							return errors.New("the signal did not stop the wait")
						}
					},
				}, nil
			}
			code, out, errOut := factory(t, r.Repo, "spawn", "helper", "--", "Where is the router?")
			if code != 1 || out != "" || !strings.Contains(errOut, "context canceled") {
				t.Fatalf("spawn: code %d, out %q, err %q; want the cancelled wait", code, out, errOut)
			}
			files, _ := filepath.Glob(filepath.Join(paths.RunDir, "tech-discoverer.helper-*.agent.json"))
			child := strings.TrimSuffix(filepath.Base(files[len(files)-1]), ".agent.json")
			if want := []string{child}; !reflect.DeepEqual(sp.killed, want) {
				t.Errorf("killed %v, want %v", sp.killed, want)
			}
			if code, ok := proc.ReadExitCode(filepath.Join(paths.DoneDir, child)); !ok || code != 124 {
				t.Errorf("child's done file = %d, %v; want 124", code, ok)
			}
		})
	}
}
