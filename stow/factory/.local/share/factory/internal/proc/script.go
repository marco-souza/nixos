package proc

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SpawnRequest is one agent run.
type SpawnRequest struct {
	JobID      string
	Window     string
	Cwd        string
	Command    string
	ScriptFile string
	LogFile    string
	DoneFile   string
	// Tail is the harness to format output for ("claude", "pi"); "" means none.
	Tail string
	// Parent is the window to split from, when the spawner can; "" opens a
	// window of its own.
	Parent string
	// Env is exported by the run script, sorted by key.
	Env map[string]string
	// Interactive runs Command directly on the terminal, with no tee and no
	// tail, so a TUI keeps its terminal.
	Interactive bool
	// Marker is a file the script removes when it ends, but only while the
	// file still holds MarkerToken: a newer owner's marker stays. "" is none.
	Marker, MarkerToken string
}

// Spawner starts agents and the driver in the background.
type Spawner interface {
	Start(ctx context.Context, req SpawnRequest) error
	IsAlive(jobID, window string) bool
	Kill(jobID, window string)
	// KillAgents stops every agent of the job, not the driver.
	KillAgents(jobID string)
	// RespawnDriver starts the job's driver in the background, replacing a
	// running one. It errors when it can't start.
	RespawnDriver(jobID, cwd, driverCmd string) error
	// Detach starts argv in cwd in the background, with its output in
	// logFile; it outlives this process. For `factory new` from the
	// dashboard, before there is a job. It errors when it can't start.
	Detach(argv []string, cwd, logFile string) error
}

// Shq single-quotes s for bash.
func Shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// WriteRunScript writes req.ScriptFile and returns its content. self is the
// factory binary the output pipes through. The run gets its own scratch
// folder, req.ScriptFile + ".tmp", as TMPDIR; the script deletes it when the
// command exits.
func WriteRunScript(self string, req SpawnRequest) (string, error) {
	tail := ""
	if req.Tail != "" {
		tail = " | " + Shq(self) + " tail --format " + req.Tail
	}
	// A bad cwd must still leave an exit code, or the waiter runs to its timeout.
	cdFail := "{ echo 97 > " + Shq(req.DoneFile) + "; exit 97; }"
	// Each run gets its own scratch folder, deleted here: agents can't run
	// `rm -rf` (the managed policy denies it). Playwright saves into it too.
	tmp := Shq(req.ScriptFile + ".tmp")
	release := ""
	if req.Marker != "" {
		m := Shq(req.Marker)
		release = `[ "$(cat ` + m + ` 2>/dev/null)" = ` + Shq(req.MarkerToken) + ` ] && rm -f ` + m
	}
	lines := []string{"#!/usr/bin/env bash", "set -o pipefail"}
	if release != "" {
		// A closed terminal or tab, or a kill, releases the marker and
		// exits: a killed script never writes the done file.
		lines = append(lines, "trap "+Shq(release+"; rm -rf "+tmp+"; exit 129")+" HUP TERM")
	}
	lines = append(lines,
		"cd "+Shq(req.Cwd)+" || "+cdFail,
		"mkdir -p "+tmp+" && export TMPDIR="+tmp+" PLAYWRIGHT_MCP_OUTPUT_DIR="+tmp+"/playwright",
	)
	for _, k := range slices.Sorted(maps.Keys(req.Env)) {
		lines = append(lines, "export "+k+"="+Shq(req.Env[k]))
	}
	if req.Interactive {
		lines = append(lines, req.Command, `status="$?"`)
	} else {
		lines = append(lines, req.Command+" 2>&1 | tee -a "+Shq(req.LogFile)+tail, `status="${PIPESTATUS[0]}"`)
	}
	lines = append(lines, "rm -rf "+tmp, `echo "$status" > `+Shq(req.DoneFile))
	if release != "" {
		lines = append(lines, release)
	}
	script := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(req.ScriptFile, []byte(script), 0o600); err != nil {
		return "", err
	}
	return script, nil
}

// InlineSpawner has the Spawner contract without processes: Start runs the
// script to completion. For the grill, tests and --inline.
type InlineSpawner struct {
	Exec Runner
	Self string
}

// Start implements Spawner.
func (s InlineSpawner) Start(ctx context.Context, req SpawnRequest) error {
	if _, err := WriteRunScript(s.Self, req); err != nil {
		return err
	}
	_, err := s.Exec.Run(ctx, []string{"bash", req.ScriptFile}, Opts{})
	return err
}

// IsAlive implements Spawner.
func (InlineSpawner) IsAlive(string, string) bool { return false }

// Kill implements Spawner.
func (InlineSpawner) Kill(string, string) {}

// KillAgents implements Spawner.
func (InlineSpawner) KillAgents(string) {}

// RespawnDriver implements Spawner.
func (InlineSpawner) RespawnDriver(string, string, string) error { return nil }

// Detach implements Spawner.
func (InlineSpawner) Detach([]string, string, string) error { return nil }

// WaitOptions control WaitForFile.
type WaitOptions struct {
	Timeout time.Duration
	Poll    time.Duration
	Sleep   func(ctx context.Context, d time.Duration) error
	Now     func() time.Time
	// Paused, while it returns true, stops the time from counting toward
	// Timeout. Nil: never paused.
	Paused func() bool
}

// WaitForFile checks pred first, then every Poll until Timeout has passed. It
// reports whether pred became true; the error is ctx's.
func WaitForFile(ctx context.Context, pred func() bool, o WaitOptions) (bool, error) {
	last := o.Now()
	var counted time.Duration
	for {
		if pred() {
			return true, nil
		}
		// The time since the last check counts unless the wait is paused now.
		now := o.Now()
		if o.Paused == nil || !o.Paused() {
			counted += now.Sub(last)
		}
		last = now
		if counted >= o.Timeout {
			return false, nil
		}
		if err := o.Sleep(ctx, o.Poll); err != nil {
			return false, err
		}
	}
}

// ReadExitCode is the exit code in a done file; ok is false when the file is
// missing or does not hold an integer.
func ReadExitCode(doneFile string) (code int, ok bool) {
	b, err := os.ReadFile(doneFile)
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, false
	}
	return n, true
}

// pidFile is where agent name's pid is kept.
func pidFile(runDir, name string) string { return filepath.Join(runDir, name+".pid") }
