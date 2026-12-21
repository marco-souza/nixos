package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// Approve accepts human review without merging, or goes on past an escalation.
func Approve(ctx context.Context, repo, id string, d deps.Deps) (job.Job, error) {
	j, err := transition(repo, id, machine.Command{Kind: machine.CmdApprove}, d, nil)
	if err != nil {
		return job.Job{}, err
	}
	if j.Stage == job.StageDone {
		var statusErr error
		if j.PR != "" {
			statusErr = updatePRStatus(ctx, repo, j, d)
		}
		var driverErr error
		if j.Spawner == "rex" {
			driverErr = restartDriver(j, d, repo)
		}
		return j, errors.Join(statusErr, driverErr)
	}
	return j, restartDriver(j, d, repo)
}

func updatePRStatus(ctx context.Context, repo string, j job.Job, d deps.Deps) error {
	cfg, err := config.Load(repo)
	if err != nil {
		return err
	}
	body, err := d.GH.ViewBody(ctx, j.PR)
	if err != nil {
		return err
	}
	paths := job.NewPaths(repo, j.ID)
	var docs []string
	for _, kind := range job.DocKinds {
		file := paths.Doc(kind)
		if _, err := os.Stat(file); err == nil {
			if rel, err := filepath.Rel(repo, file); err == nil {
				docs = append(docs, filepath.ToSlash(rel))
			}
		}
	}
	body = ui.MergeStatus(strings.TrimRight(body, " \t\r\n"), ui.RenderStatus(j, cfg, docs))
	file := filepath.Join(paths.JobDir, "pr-body.md")
	if err := os.WriteFile(file, []byte(strings.TrimRight(body, " \t\r\n")+"\n"), 0o600); err != nil {
		return err
	}
	return d.GH.EditBody(ctx, j.PR, file)
}

// Retry retries the step a needs-human job failed (one more trip at the trip
// cap) and restarts the driver.
func Retry(_ context.Context, repo, id string, d deps.Deps) (job.Job, error) {
	j, err := transition(repo, id, machine.Command{Kind: machine.CmdRetry}, d, nil)
	if err != nil {
		return job.Job{}, err
	}
	return j, restartDriver(j, d, repo)
}
