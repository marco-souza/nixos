package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

type runningSpawner struct{ stopped bool }

func (s *runningSpawner) Start(context.Context, proc.SpawnRequest) error { return nil }
func (s *runningSpawner) IsAlive(_, window string) bool                  { return window == "driver" }
func (s *runningSpawner) Kill(_, _ string)                               { s.stopped = true }
func (s *runningSpawner) KillAgents(string)                              { s.stopped = true }
func (s *runningSpawner) RespawnDriver(string, string, string) error     { return nil }

func TestPendingFeedbackSortsBySequenceNumber(t *testing.T) {
	paths := job.NewPaths(t.TempDir(), "job")
	if err := os.MkdirAll(paths.FeedbackQueueDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, number := range []int{10, 2} {
		if err := writeExclusive(paths.PendingFeedback(number), []byte("note")); err != nil {
			t.Fatal(err)
		}
	}
	files, err := pendingFeedback(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "feedback-2.md" || filepath.Base(files[1]) != "feedback-10.md" {
		t.Fatalf("feedback order = %v", files)
	}
}

func TestFeedbackQueuesDurablyWhileDriverRuns(t *testing.T) {
	repo := t.TempDir()
	paths := job.NewPaths(repo, "job-1")
	if err := os.MkdirAll(paths.JobDir, 0o750); err != nil {
		t.Fatal(err)
	}
	j := job.New(job.NewArgs{ID: "job-1", Feature: "x", Branch: "fix/job-1", Base: "main", Repo: repo, Now: time.Now()})
	j.Stage, j.WaitingFor, j.Circuit = job.StageBuild, "", job.CircuitShort
	if err := job.Save(paths.JobFile, &j, time.Now()); err != nil {
		t.Fatal(err)
	}
	spawner := &runningSpawner{}
	got, err := Feedback(context.Background(), repo, j.ID, "Keep the change narrow.", depsForFeedback(spawner))
	if err != nil {
		t.Fatal(err)
	}
	if !got.FeedbackQueued || got.Cycle != 1 || got.Stage != job.StageBuild || got.PendingFeedback != 1 {
		t.Fatalf("returned job = %+v; want queued without a state transition", got)
	}
	if spawner.stopped {
		t.Fatal("queued feedback stopped the running driver or workers")
	}
	queued, err := os.ReadFile(paths.PendingFeedback(1))
	if err != nil || !strings.Contains(string(queued), "Keep the change narrow.") {
		t.Fatalf("queued file = %q, err = %v", queued, err)
	}
	saved, err := job.Load(paths.JobFile)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Cycle != 1 || saved.Stage != job.StageBuild || saved.PendingFeedback != 1 {
		t.Fatalf("persisted job changed before checkpoint: %+v", saved)
	}
}

func depsForFeedback(spawner proc.Spawner) deps.Deps {
	return deps.Deps{Spawner: spawner, Now: time.Now}
}
