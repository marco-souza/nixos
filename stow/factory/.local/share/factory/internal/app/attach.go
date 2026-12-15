package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/handoff"
	"github.com/marco-souza/nixos/stow/factory/internal/harness"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

// attachPoll is how often attach checks whether the TUI in a rex tab exited.
const attachPoll = time.Second

// AttachResult is how a factory attach ended.
type AttachResult struct {
	Window string
	// Settled: the job was stopped on this agent's failure, its output
	// failed before the TUI and passes after, and the job resumes.
	Settled bool
	// Problem is why the output of a needs-human job still fails.
	Problem string
}

// Attach hands an agent's harness session to the human: it stops the agent
// and opens the interactive TUI on its session, in a focused rex tab or, for
// a process job or with tty, in this terminal. The TUI writes the agent's
// done file, so a waiting driver picks it up. A job stopped on this agent's
// failure is checked here instead: an output that now passes unblocks it.
func Attach(ctx context.Context, repo, id, window string, d deps.Deps, tty bool) (AttachResult, error) {
	cur, err := findJob(repo, id)
	if err != nil {
		return AttachResult{}, err
	}
	paths := job.NewPaths(repo, id)
	// Without a window, the newest top-level agent: a subagent only by name.
	rec, ok := job.LatestAgentRecord(paths, func(a job.AgentRecord) bool {
		if window == "" {
			return a.Parent == ""
		}
		return a.Window == window
	})
	switch {
	case !ok && window == "":
		return AttachResult{}, &machine.CommandError{Msg: fmt.Sprintf("%s has no agent to attach to", id)}
	case !ok:
		return AttachResult{}, &machine.CommandError{Msg: fmt.Sprintf("%s has no agent %s (see: factory status %s)", id, window, id)}
	case rec.SessionID == "":
		return AttachResult{}, &machine.CommandError{Msg: fmt.Sprintf("%s has no session to open", rec.Window)}
	}
	cfg, err := config.Load(repo)
	if err != nil {
		return AttachResult{}, err
	}
	req, err := attachRequest(cur, rec, cfg, paths, repo, d)
	if err != nil {
		return AttachResult{}, err
	}
	// Only the failure that stopped the job is settled: its agent's output
	// fails now and passes after the TUI. Checked before the TUI changes it.
	failedBefore := stoppedOnFailure(cur) &&
		outputProblem(rec, cfg, handoff.CheckOptions{Small: cur.Small()}, paths) != ""

	// The run script removes the marker when the TUI exits, even if this
	// command was stopped. The token makes it this attach's: a later attach
	// of the same agent writes its own, and the older script leaves it be.
	marker, token := paths.Attached(rec.Base), newToken()
	req.Marker, req.MarkerToken = marker, token
	if err := os.WriteFile(marker, []byte(token), 0o600); err != nil {
		return AttachResult{}, err
	}
	// Never left behind, or a waiting driver waits without a timeout; but
	// kept while the TUI still runs, or the driver kills it at its timeout.
	running := false
	defer func() {
		if !running {
			_ = releaseMarker(marker, token)
		}
	}()
	// Also when it is dead: a failed agent's rex tab stays open, and the
	// TUI's tab would orphan it. Both spawners take a dead target.
	d.Spawner.Kill(id, rec.Window)
	if err := os.Remove(rec.Done); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return AttachResult{}, err
	}
	d.Log(Ok("attached to " + rec.Window))
	res := AttachResult{Window: rec.Window}
	if running, err = runAttached(ctx, req, d, cur.Spawner == "rex" && !tty); err != nil || running {
		return res, err
	}
	if err := releaseMarker(marker, token); err != nil {
		return res, err
	}
	if !failedBefore {
		return res, nil
	}
	if cur, err = findJob(repo, id); err != nil || !stoppedOnFailure(cur) {
		return res, err
	}
	if res.Problem = outputProblem(rec, cfg, handoff.CheckOptions{Small: cur.Small()}, paths); res.Problem != "" {
		return res, nil
	}
	file := paths.Decision(len(cur.Decisions) + 1)
	next, err := transition(repo, id, machine.Command{Kind: machine.CmdUnblock, File: file}, d, nil)
	if err != nil {
		return res, err
	}
	text := "# Decision for " + id + "\n\nSettled by hand in factory attach " + rec.Window + ".\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return res, err
	}
	res.Settled = true
	return res, restartDriver(next, d, repo)
}

// stoppedOnFailure reports whether j stopped on a failed step, not on a cap
// or an escalation: the only stop an agent's output can settle.
func stoppedOnFailure(j job.Job) bool {
	return j.Stage == job.StageNeedsHuman && j.WaitingFor == job.WaitFailure && j.CapHit == ""
}

// attachRequest is the interactive run of rec's session, with the role's
// harness settings resolved as for the agent itself.
func attachRequest(j job.Job, rec job.AgentRecord, cfg config.Config, paths job.Paths, repo string, d deps.Deps) (proc.SpawnRequest, error) {
	role, err := harness.LoadRole(d.Roles, rec.Role)
	if err != nil {
		return proc.SpawnRequest{}, err
	}
	h, err := harness.Resolve(role, j.Harness, cfg)
	if err != nil {
		return proc.SpawnRequest{}, err
	}
	files := harness.Files{System: rec.System, Task: rec.Task, SessionID: rec.SessionID, Harness: h.Harness}
	command, err := harness.InteractiveCommand(role, h, files, paths.JobDir)
	if err != nil {
		return proc.SpawnRequest{}, err
	}
	req := proc.SpawnRequest{
		JobID:       j.ID,
		Window:      rec.Window,
		Cwd:         rec.Cwd,
		Command:     command,
		ScriptFile:  rec.Script + ".attach.sh",
		LogFile:     rec.Log,
		DoneFile:    rec.Done,
		Env:         map[string]string{"FACTORY_JOB": j.ID, "FACTORY_WINDOW": rec.Window, "FACTORY_REPO": repo},
		Interactive: true,
	}
	maps.Copy(req.Env, harness.Env(h.Harness, cfg))
	return req, nil
}

// runAttached runs the TUI and returns when it exits: in a rex tab when
// inTab, else in this terminal. running is true when the wait on a rex tab
// stopped (Ctrl-C or ctx) while the TUI keeps running.
func runAttached(ctx context.Context, req proc.SpawnRequest, d deps.Deps, inTab bool) (running bool, err error) {
	if !inTab {
		if _, err := proc.WriteRunScript(d.Self, req); err != nil {
			return false, err
		}
		_, err := d.RunTTY(ctx, []string{"bash", req.ScriptFile}, req.Cwd)
		return false, err
	}
	if err := d.Spawner.Start(ctx, req); err != nil {
		return false, err
	}
	// Ctrl-C stops only the wait: the tab stays, and so does the marker.
	wait, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	gone := false
	_, err = proc.WaitForFile(wait, func() bool {
		if gone {
			return true
		}
		_, err := os.Stat(req.DoneFile)
		return err == nil
	}, proc.WaitOptions{
		// The human takes as long as they like.
		Timeout: math.MaxInt64,
		Poll:    attachPoll,
		Now:     d.Now,
		// A tab closed without the done file will never write one.
		Sleep: func(ctx context.Context, dur time.Duration) error {
			if d.Spawner.IsAlive(req.JobID, req.Window) {
				return d.Sleep(ctx, dur)
			}
			gone = true
			return nil
		},
	})
	switch {
	case err == nil:
		return false, nil
	case ctx.Err() == nil: // Ctrl-C
		return true, nil
	default:
		return true, err
	}
}

// newToken is a random hex string that marks one attach.
func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand does not fail on supported platforms
	return hex.EncodeToString(b[:])
}

// releaseMarker removes marker while it still holds token.
func releaseMarker(marker, token string) error {
	data, err := os.ReadFile(marker)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case string(data) != token:
		return nil
	}
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// outputProblem is why rec's output doesn't settle its step, or "".
func outputProblem(rec job.AgentRecord, cfg config.Config, opts handoff.CheckOptions, paths job.Paths) string {
	name := rec.Output
	if rel, err := filepath.Rel(paths.JobDir, rec.Output); err == nil && !strings.HasPrefix(rel, "..") {
		name = rel
	}
	data, err := os.ReadFile(rec.Output)
	switch {
	case err != nil:
		return "no output at " + name
	case strings.TrimSpace(string(data)) == "":
		return name + ": empty"
	}
	c := handoff.CheckOutputWith(handoff.Kind(rec.Kind), string(data), cfg, opts)
	switch {
	case !c.OK:
		return name + ": " + c.Problem
	case c.Verdict == "BLOCKED":
		return name + ": still BLOCKED"
	}
	return ""
}
