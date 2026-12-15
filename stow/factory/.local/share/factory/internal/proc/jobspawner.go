//go:build unix

package proc

import (
	"context"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

// JobSpawner sends each call to the spawner stored in the job: rex for
// "rex", the process spawner for anything else, including a missing job.
// Call sites keep one Spawner whatever the job was created with.
type JobSpawner struct {
	Repo    string
	Process ProcessSpawner
	Rex     RexSpawner
}

func (s JobSpawner) pick(jobID string) Spawner {
	if j, err := job.Load(job.NewPaths(s.Repo, jobID).JobFile); err == nil && j.Spawner == "rex" {
		return s.Rex
	}
	return s.Process
}

// Start implements Spawner.
func (s JobSpawner) Start(ctx context.Context, req SpawnRequest) error {
	return s.pick(req.JobID).Start(ctx, req)
}

// IsAlive implements Spawner.
func (s JobSpawner) IsAlive(jobID, window string) bool { return s.pick(jobID).IsAlive(jobID, window) }

// Kill implements Spawner.
func (s JobSpawner) Kill(jobID, window string) { s.pick(jobID).Kill(jobID, window) }

// KillAgents implements Spawner.
func (s JobSpawner) KillAgents(jobID string) { s.pick(jobID).KillAgents(jobID) }

// RespawnDriver implements Spawner.
func (s JobSpawner) RespawnDriver(jobID, cwd, driverCmd string) error {
	return s.pick(jobID).RespawnDriver(jobID, cwd, driverCmd)
}

// Detach implements Spawner. There is no job yet, so always a process.
func (s JobSpawner) Detach(argv []string, cwd, logFile string) error {
	return s.Process.Detach(argv, cwd, logFile)
}
