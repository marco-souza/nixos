package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

// Files are the prompt files a command reads. Prompt text is read from
// files, never interpolated into the command line. Harness says which
// harness the command is for; Command itself takes it from Resolved, but a
// test's replacement command line (deps.Deps.CommandFor) needs it.
type Files struct {
	System, Task string
	Harness      config.Harness
	// SessionID is the harness session the command starts (Command),
	// resumes (ResumeCommand) or opens (InteractiveCommand). Empty means
	// the harness picks its own.
	SessionID string
}

// mode is which of the three command lines build makes.
type mode int

const (
	modeRun         mode = iota // fresh headless run
	modeResume                  // headless run that resumes f.SessionID
	modeInteractive             // interactive session on f.SessionID, no prompt
)

var claudeTools = map[Tool]string{
	Read: "Read", Grep: "Grep", Glob: "Glob", Bash: "Bash", Edit: "Edit", Write: "Write",
}

var piTools = map[Tool][]string{
	Read: {"read"}, Grep: {"grep"}, Glob: {"find", "ls"}, Bash: {"bash"}, Edit: {"edit"}, Write: {"write"},
}

// writeRunFile writes a generated file into the job's run folder, outside
// the worktree, readable by the owner only.
func writeRunFile(jobDir, name string, data []byte) (string, error) {
	dir := filepath.Join(jobDir, "run")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return "", err
	}
	// WriteFile keeps the mode of a file that already exists.
	return file, os.Chmod(file, 0o600)
}

// Command is the bash command line that runs role on r.Harness. jobDir holds
// the role's inputs and outputs, outside its working directory (the
// worktree). A browser role also gets the Playwright MCP server, as a file
// written to <jobDir>/run. A non-empty f.SessionID gives the run that ID.
func Command(role Role, r Resolved, f Files, jobDir string) (string, error) {
	return build(modeRun, role, r, f, jobDir)
}

// ResumeCommand is Command for a run that resumes session f.SessionID, with
// the task file as the prompt. It fails without a session ID.
func ResumeCommand(role Role, r Resolved, f Files, jobDir string) (string, error) {
	if f.SessionID == "" {
		return "", fmt.Errorf("resume %s: no session ID", role.Name)
	}
	return build(modeResume, role, r, f, jobDir)
}

// InteractiveCommand opens session f.SessionID for a person: the same model,
// permission and tool flags as Command, but no prompt and no machine output.
// It fails without a session ID.
func InteractiveCommand(role Role, r Resolved, f Files, jobDir string) (string, error) {
	if f.SessionID == "" {
		return "", fmt.Errorf("open %s: no session ID", role.Name)
	}
	return build(modeInteractive, role, r, f, jobDir)
}

// build holds the flag building shared by the three commands, so they
// cannot drift apart.
func build(m mode, role Role, r Resolved, f Files, jobDir string) (string, error) {
	task := `"$(cat ` + proc.Shq(f.Task) + `)"`
	if r.Harness == config.Claude {
		allowed := make([]string, 0, len(role.Tools))
		for _, t := range role.Tools {
			allowed = append(allowed, claudeTools[t])
		}
		var denied []string
		for _, t := range tools {
			if !slices.Contains(role.Tools, t) {
				denied = append(denied, claudeTools[t])
			}
		}
		denied = append(denied, "Agent")
		args := []string{"claude"}
		if m == modeInteractive {
			args = append(args, "--resume", f.SessionID)
		} else {
			args = append(args, "-p", task)
		}
		// The prompt flag is per invocation: a resumed session does not keep it.
		args = append(args, "--append-system-prompt-file", proc.Shq(f.System))
		if r.Model != "" {
			args = append(args, "--model", proc.Shq(r.Model))
		}
		switch {
		case m == modeResume:
			args = append(args, "--resume", f.SessionID)
		case m == modeRun && f.SessionID != "":
			args = append(args, "--session-id", f.SessionID)
		}
		args = append(args, "--permission-mode", "auto",
			// Variadic like --mcp-config: each must be followed by another option, never by the prompt.
			"--add-dir", proc.Shq(jobDir))
		// No --strict-mcp-config: agents get the user's MCP servers (tickets, Slack, docs). Auto mode gates risky calls.
		if role.Browser {
			cfg, err := claudeMCPConfig(Playwright)
			if err != nil {
				return "", err
			}
			file, err := writeRunFile(jobDir, "playwright.mcp.json", cfg)
			if err != nil {
				return "", fmt.Errorf("write playwright config: %w", err)
			}
			args = append(args, "--mcp-config", proc.Shq(file))
			allowed = append(allowed, PlaywrightTools...)
		}
		args = append(args,
			"--allowedTools", proc.Shq(strings.Join(allowed, ",")),
			"--disallowedTools", proc.Shq(strings.Join(denied, ",")))
		if m != modeInteractive {
			args = append(args, "--output-format", "stream-json", "--verbose")
		}
		return strings.Join(args, " "), nil
	}

	var allowed []string
	for _, t := range role.Tools {
		allowed = append(allowed, piTools[t]...)
	}
	args := []string{"pi"}
	if m == modeInteractive {
		args = append(args, "--session", f.SessionID)
	} else {
		args = append(args, "-p")
	}
	args = append(args, "--append-system-prompt", proc.Shq(f.System))
	if r.Model != "" {
		args = append(args, "--model", proc.Shq(r.Model))
	}
	if role.Browser {
		ext, err := piExtension(Playwright)
		if err != nil {
			return "", err
		}
		file, err := writeRunFile(jobDir, "playwright.pi.js", ext)
		if err != nil {
			return "", fmt.Errorf("write playwright extension: %w", err)
		}
		args = append(args, "-e", proc.Shq(file))
		allowed = append(allowed, PlaywrightTools...)
	}
	switch {
	case m == modeResume:
		args = append(args, "--session", f.SessionID)
	case m == modeRun && f.SessionID != "":
		args = append(args, "--session-id", f.SessionID)
	}
	args = append(args, "--tools", proc.Shq(strings.Join(allowed, ",")))
	if m != modeInteractive {
		args = append(args, "--mode", "json", task)
	}
	return strings.Join(args, " "), nil
}
