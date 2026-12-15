package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/harness"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

// spawnPoll is how often spawn checks the subagent cap and the child's done
// file.
const spawnPoll = 2 * time.Second

// Spawn runs a subagent of role for the agent in window parent, waits for it
// and returns its output. The child runs on the job's harness, in the
// parent's working directory, with the tools and browser both roles have. It
// never writes job.json: the driver owns it.
func Spawn(ctx context.Context, repo, id, parent, role, task string, d deps.Deps) (string, error) {
	switch {
	case parent == "":
		return "", &machine.CommandError{Msg: "factory spawn runs inside a factory agent"}
	case strings.Contains(parent, "."):
		return "", &machine.CommandError{Msg: "subagents can't spawn subagents"}
	}
	r, err := spawnRole(d.Roles, role)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(task) == "" {
		return "", &machine.CommandError{Msg: "factory spawn needs a task"}
	}
	j, err := findJob(repo, id)
	if err != nil {
		return "", err
	}
	paths := job.NewPaths(repo, id)
	from, ok := job.LatestAgentRecord(paths, func(a job.AgentRecord) bool { return a.Window == parent && a.Parent == "" })
	if !ok {
		return "", &machine.CommandError{Msg: fmt.Sprintf("%s has no agent %s", id, parent)}
	}
	parentRole, err := harness.LoadRole(d.Roles, from.Role)
	if err != nil {
		return "", err
	}
	// A child never gets more than its parent.
	r.Tools = slices.DeleteFunc(slices.Clone(r.Tools), func(t harness.Tool) bool { return !slices.Contains(parentRole.Tools, t) })
	r.Browser = r.Browser && parentRole.Browser
	cfg, err := config.Load(repo)
	if err != nil {
		return "", err
	}
	h, err := harness.Resolve(r, j.Harness, cfg)
	if err != nil {
		return "", err
	}
	for running(paths, parent, func(w string) bool { return d.Spawner.IsAlive(id, w) }) >= cfg.MaxSubagents {
		if err := d.Sleep(ctx, spawnPoll); err != nil {
			return "", err
		}
	}
	child, err := startChild(ctx, repo, j, cfg, paths, from, r, h, task, d)
	if err != nil {
		return "", err
	}
	return waitChild(ctx, id, child, paths, h.TimeoutMin, d)
}

// spawnRole is the role a subagent may run: a role file, not an include.
func spawnRole(roles fs.FS, name string) (harness.Role, error) {
	if !strings.HasPrefix(name, "_") && !strings.Contains(name, "/") {
		if r, err := harness.LoadRole(roles, name); err == nil {
			return r, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return harness.Role{}, err
		}
	}
	return harness.Role{}, &machine.CommandError{Msg: "no role " + name}
}

// running counts parent's children that have no done file and are alive or
// attached. A dead one without a done file, whose spawn died with it, gets
// one, so it never counts again; an attached one's TUI writes its own.
func running(paths job.Paths, parent string, alive func(window string) bool) int {
	files, _ := filepath.Glob(filepath.Join(paths.RunDir, "*.agent.json"))
	n := 0
	for _, f := range files {
		a, err := job.LoadAgentRecord(f)
		if err != nil || a.Parent != parent || a.Done == "" {
			continue
		}
		if _, err := os.Stat(a.Done); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if isAttached(paths, a.Base) || alive(a.Window) {
			n++
		} else {
			markDone(a.Done)
		}
	}
	return n
}

// reserveTask creates the task file of parent's next child of role, holding
// prompt, and returns the child's base. O_EXCL keeps two spawns at once from
// taking the same name.
func reserveTask(runDir, parent, role string, prompt func(base string) string) (string, error) {
	for n := 1; ; n++ {
		base := parent + "." + role + "-" + strconv.Itoa(n)
		f, err := os.OpenFile(filepath.Join(runDir, base+".task.md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(prompt(base) + "\n")
		if err := errors.Join(werr, f.Close()); err != nil {
			return "", err
		}
		return base, nil
	}
}

// startChild writes the child's prompt files, starts it and writes its
// record, splitting the parent's window where the spawner can.
func startChild(ctx context.Context, repo string, j job.Job, cfg config.Config, paths job.Paths, from job.AgentRecord, r harness.Role, h harness.Resolved, task string, d deps.Deps) (job.AgentRecord, error) {
	for _, dir := range []string{paths.RunDir, paths.LogsDir, paths.DoneDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return job.AgentRecord{}, err
		}
	}
	output := func(base string) string { return filepath.Join(paths.RunDir, base+".out.md") }
	base, err := reserveTask(paths.RunDir, from.Window, r.Name, func(base string) string {
		return harness.TaskPrompt(harness.TaskContext{Job: j, Paths: paths, Assignment: task, Output: output(base)})
	})
	if err != nil {
		return job.AgentRecord{}, err
	}
	b := filepath.Join(paths.RunDir, base)
	files := harness.Files{System: b + ".system.md", Task: b + ".task.md", Harness: h.Harness, SessionID: harness.NewSessionID()}
	if err := os.WriteFile(files.System, []byte(r.Body+"\n"), 0o600); err != nil {
		return job.AgentRecord{}, err
	}
	var command string
	if d.CommandFor != nil {
		command = d.CommandFor(r.Name, files)
	} else if command, err = harness.Command(r, h, files, paths.JobDir); err != nil {
		return job.AgentRecord{}, err
	}
	rec := job.AgentRecord{
		Base: base, Window: base, Role: r.Name, Parent: from.Window, SessionID: files.SessionID,
		Harness: string(h.Harness), Output: output(base), Assignment: task,
		System: files.System, Task: files.Task, Script: b + ".sh",
		Log: filepath.Join(paths.LogsDir, base+".log"), Done: filepath.Join(paths.DoneDir, base), Cwd: from.Cwd,
	}
	req := proc.SpawnRequest{
		JobID:      j.ID,
		Window:     base,
		Cwd:        rec.Cwd,
		Command:    command,
		ScriptFile: rec.Script,
		LogFile:    rec.Log,
		DoneFile:   rec.Done,
		Tail:       string(h.Harness),
		Parent:     from.Window,
		Env:        map[string]string{"FACTORY_JOB": j.ID, "FACTORY_WINDOW": base, "FACTORY_REPO": repo},
	}
	maps.Copy(req.Env, harness.Env(h.Harness, cfg))
	// The record only once the child runs: running() takes a record whose
	// child is not alive for a dead one.
	if err := d.Spawner.Start(ctx, req); err != nil {
		return job.AgentRecord{}, err
	}
	if err := job.SaveAgentRecord(paths.AgentRecord(base), rec); err != nil {
		d.Spawner.Kill(j.ID, base)
		return job.AgentRecord{}, err
	}
	if err := job.AppendActivity(paths.ActivityLog, fmt.Sprintf("spawn %s (%s)", base, h.Harness), d.Now()); err != nil {
		return job.AgentRecord{}, err
	}
	return rec, nil
}

// isAttached reports whether a human holds agent base (factory attach).
func isAttached(paths job.Paths, base string) bool {
	_, err := os.Stat(paths.Attached(base))
	return err == nil
}

// waitChild waits for the child's done file and returns its output. As in the
// driver, while a human is attached the child was killed on purpose and its
// TUI writes the done file: the time doesn't count, and it is never gone.
func waitChild(ctx context.Context, id string, c job.AgentRecord, paths job.Paths, timeoutMin int, d deps.Deps) (string, error) {
	attached := func() bool { return isAttached(paths, c.Base) }
	gone := false
	ok, err := proc.WaitForFile(ctx, func() bool {
		if gone {
			return true
		}
		_, err := os.Stat(c.Done)
		return err == nil
	}, proc.WaitOptions{
		Timeout: time.Duration(timeoutMin) * time.Minute,
		Poll:    spawnPoll,
		Now:     d.Now,
		Paused:  attached,
		// A window that vanished without its done file will never write one.
		Sleep: func(ctx context.Context, dur time.Duration) error {
			if attached() || d.Spawner.IsAlive(id, c.Window) {
				return d.Sleep(ctx, dur)
			}
			gone = true
			return nil
		},
	})
	if err != nil {
		// Stopped while waiting: the child goes too.
		d.Spawner.Kill(id, c.Window)
		markDone(c.Done)
		return "", err
	}
	if !ok {
		d.Spawner.Kill(id, c.Window)
		markDone(c.Done)
		return "", fmt.Errorf("%s timed out after %d min", c.Window, timeoutMin)
	}
	code, ok := proc.ReadExitCode(c.Done)
	switch {
	case !ok:
		markDone(c.Done)
		return "", fmt.Errorf("%s closed before it finished", c.Window)
	case code != 0:
		// A failed window stays open for inspection.
		return "", fmt.Errorf("%s exited with code %d", c.Window, code)
	}
	data, err := os.ReadFile(c.Output)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("%s wrote no output", c.Window)
	}
	d.Spawner.Kill(id, c.Window)
	return string(data), nil
}

// markDone ends a child that will never write its done file, so it stops
// counting toward the cap. A done file already there is kept.
func markDone(file string) {
	// file is a done file spawn named, in the job folder.
	_ = os.MkdirAll(filepath.Dir(file), 0o750)                            //nolint:gosec // see above
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // see above
	if err != nil {
		return
	}
	_, _ = f.WriteString("124\n")
	_ = f.Close()
}
