//go:build unix

package proc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

// RexSpawner runs the driver and workers in a per-job Rex session. Closing
// that session stops its processes; the job's checkpoints remain on disk.
type RexSpawner struct {
	Repo string
	Self string
	Exec Runner
}

type rexBlock struct {
	Block       string `json:"block"`
	Window      string `json:"window,omitempty"`
	Label       string `json:"label"`
	Done        string `json:"done,omitempty"`
	Placeholder bool   `json:"placeholder,omitempty"`
	Pending     bool   `json:"pending,omitempty"`
}

type rexCreated struct {
	SessionID      string   `json:"session_id"`
	BlockIDs       []string `json:"block_ids"`
	InitialWindows []struct {
		WindowID string   `json:"window_id"`
		BlockIDs []string `json:"block_ids"`
	} `json:"initial_windows"`
	WindowID string `json:"window_id,omitempty"`
}

type rexSessionList struct {
	Sessions []struct {
		ID    string `json:"session_id"`
		Label string `json:"label"`
	} `json:"sessions"`
}

type rexSessionView struct {
	Windows []struct {
		ID     string `json:"window_id"`
		Label  string `json:"label"`
		Layers []struct {
			Blocks []struct {
				ID    string `json:"block_id"`
				Label string `json:"label"`
			} `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

func (s RexSpawner) paths(id string) job.Paths { return job.NewPaths(s.Repo, id) }

func (s RexSpawner) sessionLabel(id string) string {
	sum := sha256.Sum256([]byte(s.Repo))
	return fmt.Sprintf("factory-%s-%s", id, hex.EncodeToString(sum[:4]))
}

func (s RexSpawner) driverDone(id string) string {
	return filepath.Join(s.paths(id).RunDir, "driver.done")
}

func (s RexSpawner) session(id string) (string, bool) {
	b, err := os.ReadFile(s.paths(id).RexSession())
	v := strings.TrimSpace(string(b))
	return v, err == nil && v != ""
}

func (s RexSpawner) readBlock(id, window string) (rexBlock, bool) {
	b, err := os.ReadFile(s.paths(id).RexBlock(window))
	if err != nil {
		return rexBlock{}, false
	}
	var r rexBlock
	if json.Unmarshal(b, &r) != nil || (r.Block == "" && !r.Pending) {
		return rexBlock{}, false
	}
	return r, true
}

func (s RexSpawner) writeBlock(id, window string, ref rexBlock) error {
	data, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	return writeAtomic(s.paths(id).RexBlock(window), append(data, '\n'))
}

func writeAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // file is built from trusted Rex job paths
		return err
	}
	return os.Rename(tmp, file)
}

func (s RexSpawner) rex(ctx context.Context, args ...string) (Result, error) {
	argv := append([]string{"rex"}, args...)
	r, err := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	if err != nil {
		return Result{}, err
	}
	return r, Check(argv, r)
}

func notFound(r Result) bool {
	return r.Code == 3 || strings.Contains(strings.ToLower(r.Stderr), "not found") || strings.Contains(strings.ToLower(r.Stderr), "not_found")
}

func (s RexSpawner) sessionExists(ctx context.Context, id string) (bool, error) {
	r, err := s.Exec.Run(ctx, []string{"rex", "session", "inspect", id, "--json"}, Opts{Dir: s.Repo})
	if err != nil {
		return false, err
	}
	if r.Code == 0 {
		return true, nil
	}
	if notFound(r) {
		return false, nil
	}
	return false, Check([]string{"rex", "session", "inspect", id, "--json"}, r)
}

func (s RexSpawner) findSession(ctx context.Context, label string) (string, error) {
	r, err := s.rex(ctx, "api", "call", "session.list")
	if err != nil {
		return "", err
	}
	var list rexSessionList
	if err := json.Unmarshal([]byte(r.Stdout), &list); err != nil {
		return "", fmt.Errorf("parse Rex session list: %w", err)
	}
	for _, item := range list.Sessions {
		if item.Label == label {
			return item.ID, nil
		}
	}
	return "", nil
}

func (s RexSpawner) view(ctx context.Context, sid string) (rexSessionView, error) {
	r, err := s.rex(ctx, "api", "call", "session.view", "--session", sid)
	if err != nil {
		return rexSessionView{}, err
	}
	var v rexSessionView
	if err := json.Unmarshal([]byte(r.Stdout), &v); err != nil {
		return rexSessionView{}, fmt.Errorf("parse Rex session view: %w", err)
	}
	return v, nil
}

func (s RexSpawner) setBlockLabel(ctx context.Context, sid, block, label string) error {
	args, err := json.Marshal(map[string]string{"block_id": block, "label": label})
	if err != nil {
		return err
	}
	_, err = s.rex(ctx, "api", "call", "session.set_block_label", string(args), "--session", sid)
	return err
}

func (s RexSpawner) findWindow(ctx context.Context, sid, label string) (rexBlock, bool, error) {
	v, err := s.view(ctx, sid)
	if err != nil {
		return rexBlock{}, false, err
	}
	for _, w := range v.Windows {
		if w.Label != label {
			continue
		}
		for _, layer := range w.Layers {
			if len(layer.Blocks) > 0 && layer.Blocks[0].ID != "" {
				return rexBlock{Block: layer.Blocks[0].ID, Window: w.ID, Label: label}, true, nil
			}
		}
	}
	return rexBlock{}, false, nil
}

func (s RexSpawner) findBlock(ctx context.Context, sid, label string) (rexBlock, bool, error) {
	v, err := s.view(ctx, sid)
	if err != nil {
		return rexBlock{}, false, err
	}
	for _, window := range v.Windows {
		for _, layer := range window.Layers {
			for _, block := range layer.Blocks {
				if block.ID != "" && block.Label == label {
					return rexBlock{Block: block.ID, Window: window.ID, Label: label}, true, nil
				}
			}
		}
	}
	return rexBlock{}, false, nil
}

// rememberSession saves a confirmed session ID and its console block.
func (s RexSpawner) rememberSession(ctx context.Context, id, sid string) error {
	if err := writeAtomic(s.paths(id).RexSession(), []byte(sid+"\n")); err != nil {
		return err
	}
	ref, ok, err := s.findWindow(ctx, sid, "job")
	if err != nil || !ok {
		return err
	}
	if err := s.setBlockLabel(ctx, sid, ref.Block, "factory-console"); err != nil {
		return err
	}
	ref.Label, ref.Placeholder = "factory-console", true
	return s.writeBlock(id, "console", ref)
}

// ensureSession reuses a recorded session, recreates only one Rex confirms is
// gone, and reconciles an ambiguous `rex new` before another create.
func (s RexSpawner) lock(id string) (func(), error) {
	p := s.paths(id)
	if err := os.MkdirAll(p.RunDir, 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.RunDir, "rex.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func (s RexSpawner) ensureSession(ctx context.Context, id, cwd string) (string, error) {
	release, err := s.lock(id)
	if err != nil {
		return "", err
	}
	defer release()
	return s.ensureSessionLocked(ctx, id, cwd)
}

func (s RexSpawner) ensureSessionLocked(ctx context.Context, id, cwd string) (string, error) {
	label := s.sessionLabel(id)
	if sid, ok := s.session(id); ok {
		found, err := s.sessionExists(ctx, sid)
		if err != nil {
			return "", fmt.Errorf("inspect Rex session %s: %w", sid, err)
		}
		if found {
			return sid, nil
		}
	}
	if sid, err := s.findSession(ctx, label); err != nil {
		return "", err
	} else if sid != "" {
		return sid, s.rememberSession(ctx, id, sid)
	}
	argv := []string{"rex", "new", label, "--cwd", cwd, "--window", "job", "--keep-open", "--json", "--", "sleep", "2147483647"}
	r, runErr := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	var created rexCreated
	valid := runErr == nil && r.Code == 0 && json.Unmarshal([]byte(r.Stdout), &created) == nil && created.SessionID != ""
	if valid {
		return created.SessionID, s.rememberSession(ctx, id, created.SessionID)
	}

	// The request may have reached Rex before timing out or printing malformed
	// output. Reconcile by the unique label before deciding whether to retry.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	sid, findErr := s.findSession(checkCtx, label)
	if findErr == nil && sid != "" {
		return sid, s.rememberSession(checkCtx, id, sid)
	}
	if findErr != nil {
		return "", errors.Join(runErr, findErr)
	}
	if runErr != nil {
		return "", fmt.Errorf("create Rex job session: %w", runErr)
	}
	if r.Code != 0 {
		return "", Check(argv, r)
	}
	return "", fmt.Errorf("rex new returned no session ID: %q", r.Stdout)
}

func (s RexSpawner) openWindow(ctx context.Context, sid, label, cwd, command string) (rexBlock, error) {
	// Reconcile first: this handles a previous launch whose client lost the reply.
	if ref, ok, err := s.findWindow(ctx, sid, label); err != nil {
		return rexBlock{}, err
	} else if ok {
		return ref, nil
	}
	argv := []string{"rex", "window", "new", "--session", sid, label, "--cwd", cwd, "--focus=false", "--keep-open", "--json", "--", "bash", "-c", command}
	r, err := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	if err == nil && r.Code == 0 {
		var created rexCreated
		if json.Unmarshal([]byte(r.Stdout), &created) == nil && len(created.BlockIDs) > 0 {
			return rexBlock{Block: created.BlockIDs[0], Window: created.WindowID, Label: label}, nil
		}
	}
	// A timeout, lost response or malformed response is not permission to
	// launch again. Reconcile the exact window label against the live session.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if ref, ok, viewErr := s.findWindow(checkCtx, sid, label); viewErr == nil && ok {
		return ref, nil
	}
	if err != nil {
		return rexBlock{}, fmt.Errorf("launch Rex window %s: %w", label, err)
	}
	if r.Code != 0 {
		return rexBlock{}, Check(argv, r)
	}
	return rexBlock{}, fmt.Errorf("rex window %s returned no resource ID: %q", label, r.Stdout)
}

// Start launches one worker window and records its explicit block ID.
func (s RexSpawner) openSplit(ctx context.Context, sid, parent, label, cwd, command string) (rexBlock, error) {
	if ref, ok, err := s.findBlock(ctx, sid, label); err != nil {
		return rexBlock{}, err
	} else if ok {
		return ref, nil
	}
	focus := "--focus=false"
	if strings.HasPrefix(label, "driver-") {
		focus = "--focus=true"
	}
	argv := []string{"rex", "split", "--session", sid, "--block", parent, "--split=below", "--ratio", "30", focus, "--keep-open", "--cwd", cwd, "--label", label, "--json", "--", "bash", "-c", command}
	r, err := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	if err == nil && r.Code == 0 {
		var created rexCreated
		if json.Unmarshal([]byte(r.Stdout), &created) == nil && len(created.BlockIDs) > 0 {
			return rexBlock{Block: created.BlockIDs[0], Window: created.WindowID, Label: label}, nil
		}
	}
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if ref, ok, viewErr := s.findBlock(checkCtx, sid, label); viewErr == nil && ok {
		return ref, nil
	}
	if err != nil {
		return rexBlock{}, fmt.Errorf("launch Rex split %s: %w", label, err)
	}
	if r.Code != 0 {
		return rexBlock{}, Check(argv, r)
	}
	return rexBlock{}, fmt.Errorf("rex split %s returned no resource ID: %q", label, r.Stdout)
}

func (s RexSpawner) ensureConsole(ctx context.Context, id, sid string) (rexBlock, error) {
	p := s.paths(id)
	if ref, ok := s.readBlock(id, "console"); ok {
		found, err := s.inspectBlock(ctx, sid, ref.Block)
		if err != nil {
			return rexBlock{}, err
		}
		if found {
			if err := s.setBlockLabel(ctx, sid, ref.Block, "factory-console"); err != nil {
				return rexBlock{}, err
			}
			ref.Label = "factory-console"
			return ref, nil
		}
	}
	if ref, ok, err := s.findBlock(ctx, sid, "factory-console"); err != nil {
		return rexBlock{}, err
	} else if ok {
		ref.Placeholder = true
		if err := s.writeBlock(id, "console", ref); err != nil {
			return rexBlock{}, err
		}
		return ref, nil
	}

	var anchor rexBlock
	if old, ok := s.readBlock(id, "console"); ok && old.Window != "" {
		view, err := s.view(ctx, sid)
		if err != nil {
			return rexBlock{}, err
		}
		for _, window := range view.Windows {
			if window.ID == old.Window {
				for _, layer := range window.Layers {
					if len(layer.Blocks) > 0 {
						anchor = rexBlock{Block: layer.Blocks[0].ID, Window: window.ID}
						break
					}
				}
			}
		}
	}
	if anchor.Block == "" {
		if ref, ok, err := s.findWindow(ctx, sid, "job"); err != nil {
			return rexBlock{}, err
		} else if ok {
			anchor = ref
		}
	}
	var ref rexBlock
	var err error
	if anchor.Block != "" {
		ref, err = s.openSplit(ctx, sid, anchor.Block, "factory-console", p.Worktree, "exec sleep 2147483647")
	} else {
		ref, err = s.openWindow(ctx, sid, "job", p.Worktree, "exec sleep 2147483647")
		if err == nil {
			err = s.setBlockLabel(ctx, sid, ref.Block, "factory-console")
		}
	}
	if err != nil {
		return rexBlock{}, err
	}
	ref.Label, ref.Placeholder = "factory-console", true
	if err := s.writeBlock(id, "console", ref); err != nil {
		return rexBlock{}, err
	}
	return ref, nil
}

// Start implements Spawner by launching a worker split in the job window.
func (s RexSpawner) Start(ctx context.Context, req SpawnRequest) error {
	if _, err := WriteRunScript(s.Self, req); err != nil {
		return err
	}
	sid, err := s.ensureSession(ctx, req.JobID, req.Cwd)
	if err != nil {
		return err
	}
	console, err := s.ensureConsole(ctx, req.JobID, sid)
	if err != nil {
		return err
	}
	if err := s.writeBlock(req.JobID, req.Window, rexBlock{Label: req.Window, Done: req.DoneFile, Pending: true}); err != nil {
		return err
	}
	command := "exec bash " + Shq(req.ScriptFile)
	ref, err := s.openSplit(ctx, sid, console.Block, req.Window, req.Cwd, command)
	if err != nil {
		return err
	}
	ref.Done = req.DoneFile
	return s.writeBlock(req.JobID, req.Window, ref)
}

func (s RexSpawner) inspectBlock(ctx context.Context, sid, block string) (bool, error) {
	argv := []string{"rex", "block", "inspect", "--session", sid, block, "--json"}
	r, err := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	if err != nil {
		return false, err
	}
	if r.Code == 0 {
		return true, nil
	}
	if notFound(r) {
		return false, nil
	}
	return false, Check(argv, r)
}

// Paused reports only a confirmed missing Rex job window as a pause. A timed
// out or disconnected Rex server is unknown, not evidence that the user closed it.
func (s RexSpawner) Paused(id string) bool {
	sid, ok := s.session(id)
	if !ok {
		return false
	}
	found, err := s.sessionExists(context.Background(), sid)
	if err != nil {
		return false
	}
	if !found {
		return true
	}
	console, ok := s.readBlock(id, "console")
	if !ok || console.Window == "" {
		return false
	}
	view, err := s.view(context.Background(), sid)
	if err != nil {
		return false
	}
	for _, window := range view.Windows {
		if window.ID == console.Window {
			return false
		}
	}
	return true
}

// IsAlive treats Rex errors as unknown/alive. A timeout or disconnected
// client must never cause a duplicate worker launch.
func (s RexSpawner) IsAlive(id, window string) bool {
	ref, ok := s.readBlock(id, window)
	if !ok {
		return false
	}
	sid, sessionOK := s.session(id)
	if !sessionOK {
		return true
	}
	if ref.Pending {
		resolved, found, err := s.findBlock(context.Background(), sid, ref.Label)
		if err != nil {
			return true
		}
		if !found {
			return false
		}
		resolved.Done = ref.Done
		ref = resolved
		_ = s.writeBlock(id, window, ref)
	}
	if ref.Done != "" {
		if _, err := os.Stat(ref.Done); err == nil {
			return false
		}
	}
	found, err := s.inspectBlock(context.Background(), sid, ref.Block)
	return found || err != nil
}

func (s RexSpawner) closeBlock(ctx context.Context, sid, block string) error {
	argv := []string{"rex", "block", "close", "--session", sid, block}
	r, err := s.Exec.Run(ctx, argv, Opts{Dir: s.Repo})
	if err != nil {
		return err
	}
	if r.Code == 0 || notFound(r) {
		return nil
	}
	return Check(argv, r)
}

// Kill closes an unfinished worker. Successful Rex windows stay open in the
// job session so their final output remains available for inspection.
func (s RexSpawner) Kill(id, window string) { s.kill(id, window, false) }

func (s RexSpawner) kill(id, window string, force bool) {
	ref, ok := s.readBlock(id, window)
	if !ok {
		return
	}
	sid, hasSession := s.session(id)
	if !hasSession {
		return
	}
	if ref.Pending {
		ctx := context.Background()
		resolved, found, err := s.findBlock(ctx, sid, ref.Label)
		if err != nil {
			return
		}
		if !found {
			// A timed-out create can still be settling at the server. Require a
			// second live view before treating absence as a confirmed no-launch.
			time.Sleep(250 * time.Millisecond)
			resolved, found, err = s.findBlock(ctx, sid, ref.Label)
			if err != nil || !found {
				if err == nil {
					_ = os.Remove(s.paths(id).RexBlock(window))
				}
				return
			}
		}
		resolved.Done = ref.Done
		ref = resolved
	}
	if !force && ref.Done != "" {
		if _, err := os.Stat(ref.Done); err == nil {
			return
		}
	}
	if err := s.closeBlock(context.Background(), sid, ref.Block); err == nil {
		_ = os.Remove(s.paths(id).RexBlock(window))
	}
}

// KillAgents closes every worker but leaves the job's driver tab alone.
func (s RexSpawner) KillAgents(id string) {
	entries, err := os.ReadDir(s.paths(id).RunDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".block")
		if ok && name != "driver" && name != "console" {
			s.kill(id, name, true)
		}
	}
}

// RespawnDriver replaces a finished driver block inside the job window. Its
// pending label reconciles an ambiguous launch before another driver starts.
func (s RexSpawner) RespawnDriver(id, cwd, driverCmd string) error {
	ctx := context.Background()
	release, err := s.lock(id)
	if err != nil {
		return err
	}
	defer release()
	sid, err := s.ensureSessionLocked(ctx, id, cwd)
	if err != nil {
		return err
	}
	p := s.paths(id)
	if err := os.MkdirAll(p.LogsDir, 0o750); err != nil {
		return err
	}
	console, err := s.ensureConsole(ctx, id, sid)
	if err != nil {
		return err
	}
	old, hadOld := s.readBlock(id, "driver")
	pendingFile := filepath.Join(p.RunDir, "driver.pending")
	label := ""
	if data, err := os.ReadFile(pendingFile); err == nil {
		label = strings.TrimSpace(string(data))
		if _, doneErr := os.Stat(s.driverDone(id)); doneErr == nil {
			_ = os.Remove(pendingFile) // the earlier driver finished before its record was saved
			label = ""
		}
	}
	if hadOld && old.Block != os.Getenv("REX_BLOCK") {
		if err := s.closeBlock(ctx, sid, old.Block); err != nil {
			found, inspectErr := s.inspectBlock(ctx, sid, old.Block)
			if inspectErr != nil || found {
				return fmt.Errorf("close previous Rex driver block: %w", err)
			}
		}
	}
	if label == "" {
		label = fmt.Sprintf("driver-%d", time.Now().UnixNano())
		if err := writeAtomic(pendingFile, []byte(label+"\n")); err != nil {
			return err
		}
	}
	if err := os.Remove(s.driverDone(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	log := filepath.Join(p.LogsDir, "driver.log")
	doneFile := s.driverDone(id)
	script := "set -o pipefail; " + driverCmd + " 2>&1 | tee -a " + Shq(log) +
		"; status=${PIPESTATUS[0]}; printf '%s\\n' \"$status\" > " + Shq(doneFile) + "; exit \"$status\""
	command := "bash -c " + Shq(script)
	ref, err := s.openSplit(ctx, sid, console.Block, label, cwd, command)
	if err != nil {
		return err
	}
	ref.Done = doneFile
	if err := s.writeBlock(id, "driver", ref); err != nil {
		return err
	}
	_ = os.Remove(pendingFile)
	return nil
}

// CloseJob destroys a discarded job's Rex session and all its windows.
func (s RexSpawner) CloseJob(id string) error {
	release, err := s.lock(id)
	if err != nil {
		return err
	}
	defer release()
	sid, ok := s.session(id)
	if !ok {
		return nil
	}
	argv := []string{"rex", "api", "call", "session.destroy", "--session", sid}
	r, err := s.Exec.Run(context.Background(), argv, Opts{Dir: s.Repo})
	if err != nil {
		return err
	}
	if r.Code != 0 && !notFound(r) {
		return Check(argv, r)
	}
	_ = os.Remove(s.paths(id).RexSession())
	return nil
}

// JobSpawner dispatches each job to the execution host persisted when it was
// created. Existing v3 jobs with no spawner remain on the process host.
type JobSpawner struct {
	Repo    string
	Process Spawner
	Rex     Spawner
}

func (s JobSpawner) pick(id string) (Spawner, error) {
	j, err := job.Load(job.NewPaths(s.Repo, id).JobFile)
	if err != nil {
		return nil, fmt.Errorf("read execution host for job %s: %w", id, err)
	}
	switch j.Spawner {
	case "", "process":
		return s.Process, nil
	case "rex":
		return s.Rex, nil
	default:
		return nil, fmt.Errorf("job %s has unknown execution host %q", id, j.Spawner)
	}
}

// Start dispatches to the host persisted in the job.
func (s JobSpawner) Start(ctx context.Context, req SpawnRequest) error {
	spawner, err := s.pick(req.JobID)
	if err != nil {
		return err
	}
	return spawner.Start(ctx, req)
}

// IsAlive reports liveness on the job's persisted execution host.
func (s JobSpawner) IsAlive(id, window string) bool {
	spawner, err := s.pick(id)
	return err != nil || spawner.IsAlive(id, window)
}

// Paused reports confirmed Rex window closure for a job created on Rex.
func (s JobSpawner) Paused(id string) bool {
	spawner, err := s.pick(id)
	if err != nil {
		return false
	}
	pauser, ok := spawner.(interface{ Paused(string) bool })
	return ok && pauser.Paused(id)
}

// Kill stops one driver or worker on the job's persisted execution host.
func (s JobSpawner) Kill(id, window string) {
	if spawner, err := s.pick(id); err == nil {
		spawner.Kill(id, window)
	}
}

// KillAgents stops every worker on the job's persisted execution host.
func (s JobSpawner) KillAgents(id string) {
	if spawner, err := s.pick(id); err == nil {
		spawner.KillAgents(id)
	}
}

// RespawnDriver replaces the driver's console block on the job's host.
func (s JobSpawner) RespawnDriver(id, cwd, cmd string) error {
	spawner, err := s.pick(id)
	if err != nil {
		return err
	}
	return spawner.RespawnDriver(id, cwd, cmd)
}

// CloseJob closes a Rex session when the job uses Rex.
func (s JobSpawner) CloseJob(id string) error {
	spawner, err := s.pick(id)
	if err != nil {
		return err
	}
	closer, ok := spawner.(interface{ CloseJob(string) error })
	if !ok {
		return nil
	}
	return closer.CloseJob(id)
}

var (
	_ Spawner = RexSpawner{}
	_ Spawner = JobSpawner{}
)
