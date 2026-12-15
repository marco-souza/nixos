//go:build unix

package proc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

// RexSpawner runs each agent in a block of the job's rex session. The
// session ID is in the job's run/rex.session; each window's block is in
// run/<window>.block.
type RexSpawner struct {
	Repo string
	// Self is the factory binary the run scripts pipe their output through.
	Self string
	Exec Runner
}

// blockRef is the content of a <window>.block file.
type blockRef struct {
	Block string `json:"block"`
	// Done is the agent's done file; once it exists the agent has finished,
	// even if the block is kept open. "" when there is none.
	Done string `json:"done"`
	// Placeholder marks the stand-in driver tab of a new session.
	Placeholder bool `json:"placeholder,omitempty"`
}

// created is what `rex new`, `rex window new` and `rex split` print.
type created struct {
	SessionID      string `json:"session_id"`
	InitialWindows []struct {
		BlockIDs []string `json:"block_ids"`
	} `json:"initial_windows"`
	BlockIDs []string `json:"block_ids"`
}

func (s RexSpawner) paths(jobID string) job.Paths { return job.NewPaths(s.Repo, jobID) }

func (s RexSpawner) blockFile(jobID, window string) string {
	return filepath.Join(s.paths(jobID).RunDir, window+".block")
}

func (s RexSpawner) readBlock(jobID, window string) (blockRef, bool) {
	b, err := os.ReadFile(s.blockFile(jobID, window))
	if err != nil {
		return blockRef{}, false
	}
	var r blockRef
	if json.Unmarshal(b, &r) != nil || r.Block == "" {
		return blockRef{}, false
	}
	return r, true
}

func (s RexSpawner) writeBlock(jobID, window string, r blockRef) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.blockFile(jobID, window), b)
}

// writeFileAtomic writes to .tmp and renames, so a reader never sees half a file.
func writeFileAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// rex runs rex with args; a non-zero exit is an error.
func (s RexSpawner) rex(ctx context.Context, args ...string) (Result, error) {
	return Run(ctx, s.Exec, append([]string{"rex"}, args...), Opts{})
}

// rexNotFound is rex's exit code for a session or block that does not exist.
const rexNotFound = 3

// inspect runs a rex inspect command: found when it exits 0, not found when
// rex says the target does not exist (exit 3, or "not found" in its error).
// Anything else, a timeout or rex failing to start, is err: it says nothing
// about the target.
func (s RexSpawner) inspect(ctx context.Context, args ...string) (found bool, err error) {
	argv := append([]string{"rex"}, args...)
	r, err := s.Exec.Run(ctx, argv, Opts{})
	switch {
	case err != nil:
		return false, err
	case r.Code == 0:
		return true, nil
	case r.Code == rexNotFound || strings.Contains(r.Stderr, "not found"):
		return false, nil
	default:
		return false, Check(argv, r)
	}
}

// ok reports whether rex args exits 0.
func (s RexSpawner) ok(ctx context.Context, args ...string) bool {
	r, err := s.Exec.Run(ctx, append([]string{"rex"}, args...), Opts{})
	return err == nil && r.Code == 0
}

// session is the job's recorded rex session, without checking it exists. The
// block commands need it as -s: rex only finds a block in the caller's own
// session otherwise, and factory commands run from any terminal.
func (s RexSpawner) session(jobID string) (string, bool) {
	b, err := os.ReadFile(s.paths(jobID).RexSession())
	sid := strings.TrimSpace(string(b))
	return sid, err == nil && sid != ""
}

// ensureSession returns the job's rex session, creating it when there is no
// session file or rex says its session is not found. Any other failure to
// inspect it is returned: a second session would split the job. A new
// session starts with a placeholder driver tab, which RespawnDriver replaces.
func (s RexSpawner) ensureSession(ctx context.Context, jobID, cwd string) (string, error) {
	p := s.paths(jobID)
	if sid, ok := s.session(jobID); ok {
		found, err := s.inspect(ctx, "session", "inspect", sid, "--json")
		switch {
		case err != nil:
			return "", fmt.Errorf("rex session %s: %w", sid, err)
		case found:
			return sid, nil
		}
	}
	r, err := s.rex(ctx, "new", "factory-"+jobID, "-c", cwd, "--window", driverName, "--json",
		"--", "bash", "-c", "exec sleep infinity")
	if err != nil {
		return "", err
	}
	var c created
	if err := json.Unmarshal([]byte(r.Stdout), &c); err != nil || c.SessionID == "" {
		return "", fmt.Errorf("rex new: unexpected output %q", r.Stdout)
	}
	if err := writeFileAtomic(p.RexSession(), []byte(c.SessionID+"\n")); err != nil {
		return "", err
	}
	if len(c.InitialWindows) > 0 && len(c.InitialWindows[0].BlockIDs) > 0 {
		ref := blockRef{Block: c.InitialWindows[0].BlockIDs[0], Placeholder: true}
		if err := s.writeBlock(jobID, driverName, ref); err != nil {
			return "", err
		}
	}
	return c.SessionID, nil
}

// open runs a rex command that creates a block and returns the new block ID.
func (s RexSpawner) open(ctx context.Context, args ...string) (string, error) {
	r, err := s.rex(ctx, args...)
	if err != nil {
		return "", err
	}
	var c created
	if err := json.Unmarshal([]byte(r.Stdout), &c); err != nil || len(c.BlockIDs) == 0 {
		return "", fmt.Errorf("rex %s: unexpected output %q", args[0], r.Stdout)
	}
	return c.BlockIDs[0], nil
}

// Start implements Spawner.
func (s RexSpawner) Start(ctx context.Context, req SpawnRequest) error {
	if _, err := WriteRunScript(s.Self, req); err != nil {
		return err
	}
	sid, err := s.ensureSession(ctx, req.JobID, req.Cwd)
	if err != nil {
		return err
	}
	focus, keep := "--focus=false", []string{"--keep-open"}
	if req.Interactive {
		focus, keep = "--focus=true", nil
	}
	cmd := []string{"--", "bash", req.ScriptFile}
	window := []string{"window", "new", "-s", sid, req.Window, "-c", req.Cwd, focus}
	window = append(append(window, keep...), "--json")
	block, err := "", error(nil)
	if parent, ok := s.readBlock(req.JobID, req.Parent); ok && req.Parent != "" {
		split := []string{"split", "-s", sid, "-b", parent.Block, "--split=below", focus}
		split = append(append(split, keep...), "-c", req.Cwd, "--label", req.Window, "--json")
		block, err = s.open(ctx, append(split, cmd...)...)
		if err != nil {
			// A stale parent block: a window of its own.
			block, err = s.open(ctx, append(window, cmd...)...)
		}
	} else {
		block, err = s.open(ctx, append(window, cmd...)...)
	}
	if err != nil {
		return err
	}
	return s.writeBlock(req.JobID, req.Window, blockRef{Block: block, Done: req.DoneFile})
}

// IsAlive implements Spawner. Only rex saying the block is not found means
// it is gone: on any other failure the agent counts as alive, and the
// caller's timeout still bounds the wait.
func (s RexSpawner) IsAlive(jobID, window string) bool {
	ref, ok := s.readBlock(jobID, window)
	if !ok {
		return false
	}
	if ref.Done != "" {
		if _, err := os.Stat(ref.Done); err == nil {
			return false
		}
	}
	sid, ok := s.session(jobID)
	if !ok {
		return false
	}
	found, err := s.inspect(context.Background(), "block", "inspect", "-s", sid, ref.Block, "--json")
	return found || err != nil
}

// Kill implements Spawner. It closes the window's subagents' blocks too:
// each child has a block of its own.
func (s RexSpawner) Kill(jobID, window string) {
	s.kill(jobID, window)
	for _, child := range subagents(s.paths(jobID).RunDir, window, ".block") {
		s.kill(jobID, child)
	}
}

func (s RexSpawner) kill(jobID, window string) {
	ref, ok := s.readBlock(jobID, window)
	if !ok {
		return
	}
	sid, ok := s.session(jobID)
	if !ok {
		_ = os.Remove(s.blockFile(jobID, window))
		return
	}
	// A block that is gone already is fine.
	_ = s.ok(context.Background(), "block", "close", "-s", sid, ref.Block)
	_ = os.Remove(s.blockFile(jobID, window))
}

// KillAgents implements Spawner.
func (s RexSpawner) KillAgents(jobID string) {
	entries, err := os.ReadDir(s.paths(jobID).RunDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".block")
		if ok && name != driverName {
			s.kill(jobID, name)
		}
	}
}

// RespawnDriver implements Spawner.
func (s RexSpawner) RespawnDriver(jobID, cwd, driverCmd string) error {
	ctx := context.Background()
	p := s.paths(jobID)
	sid, err := s.ensureSession(ctx, jobID, cwd)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.LogsDir, 0o750); err != nil {
		return err
	}
	old, hadOld := s.readBlock(jobID, driverName)
	// Never close the block we run in: `factory run --here` is the driver.
	closeOld := hadOld && old.Block != os.Getenv("REX_BLOCK")
	// A placeholder is the session's only window, so closing it first could
	// end the session; a real driver goes first so two never run together.
	if closeOld && !old.Placeholder {
		_ = s.ok(ctx, "block", "close", "-s", sid, old.Block)
	}
	block, err := s.open(ctx, "window", "new", "-s", sid, driverName, "-c", cwd, "--focus=false", "--json",
		"--", "bash", "-c", driverCmd+" 2>&1 | tee -a "+Shq(filepath.Join(p.LogsDir, "driver.log")))
	if err != nil {
		return err
	}
	if closeOld && old.Placeholder {
		_ = s.ok(ctx, "block", "close", "-s", sid, old.Block)
	}
	return s.writeBlock(jobID, driverName, blockRef{Block: block})
}

// Detach implements Spawner.
func (s RexSpawner) Detach(argv []string, cwd, logFile string) error {
	return ProcessSpawner{Repo: s.Repo, Self: s.Self}.Detach(argv, cwd, logFile)
}
