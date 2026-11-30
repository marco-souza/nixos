// Command demo seeds a temporary repo with jobs in every state and serves the
// dashboard on it with fake deps: actions apply the real state machine and
// save, but nothing is spawned, pushed or closed. Every call that would have
// reached the outside is printed.
//
//	go run ./internal/testkit/demo [-dir <d>] [-port 8000]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/dashboard"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

var out sync.Mutex

func say(a ...any) {
	out.Lock()
	defer out.Unlock()
	fmt.Println(append([]any{"fake:"}, a...)...)
}

// spawner records the call and does nothing, but for Detach.
type spawner struct{ repo string }

// Detach plays `factory new`: the progress a real start logs, then a job
// waiting on its first grill question.
func (s spawner) Detach(argv []string, _, logFile string) error {
	say("detach", strings.Join(argv, " "))
	now := time.Now()
	id := now.Format("060102-150405") + "-new"
	j := job.New(job.NewArgs{ID: id, Branch: "feature/" + id, Base: "main", Feature: argv[len(argv)-1], Repo: s.repo, Harness: config.Claude, Slot: job.NextSlot(s.repo), Now: now})
	if err := job.Save(job.NewPaths(s.repo, id).JobFile, &j, now); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(logFile), 0o750); err != nil {
		return err
	}
	return os.WriteFile(logFile, []byte("✓ base main\n✓ job "+id+" on feature/"+id+"\n"), 0o600)
}

func (spawner) Start(_ context.Context, r proc.SpawnRequest) error {
	say("start", r.JobID, r.Window)
	return nil
}
func (spawner) IsAlive(string, string) bool { return false }
func (spawner) Kill(id, window string)      { say("kill", id, window) }
func (spawner) KillAgents(id string)        { say("killAgents", id) }
func (spawner) RespawnDriver(id, _, _ string) error {
	say("respawnDriver", id)
	return nil
}

// runner succeeds with empty output, so git and gh find nothing to do.
type runner struct{}

func (runner) Run(_ context.Context, argv []string, _ proc.Opts) (proc.Result, error) {
	say(strings.Join(argv, " "))
	return proc.Result{}, nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("dir", "", "the repo to seed (default: a new temp folder)")
	port := flag.Int("port", 8000, "port to listen on (0 picks a free one)")
	flag.Parse()

	repo := *dir
	if repo == "" {
		d, err := os.MkdirTemp("", "factory-demo-")
		if err != nil {
			return err
		}
		repo = d
	}
	repo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	n, err := seedRepo(repo, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("seeded %d jobs in %s\n", n, repo)

	var ex proc.Runner = runner{}
	d := deps.Deps{
		Exec:    ex,
		Spawner: spawner{repo: repo},
		Git:     &git.Git{Exec: ex, Repo: repo},
		GH:      &git.GitHub{Exec: ex, Repo: repo},
		Notify:  func(_ context.Context, title, _ string) { say("notify", title) },
		Now:     time.Now,
		Log:     func(line string) { fmt.Println(line) },
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return dashboard.Serve(ctx, repo, *port, d)
}
