package harness

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

// Error is a role that cannot be run: an unknown harness or tier.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Resolved is how one role runs: on which harness, with which model (empty:
// the harness default) and for how long.
type Resolved struct {
	Harness    config.Harness
	Model      string
	TimeoutMin int
}

// Resolve picks the model and timeout of role on the job's harness. The
// harness comes only from the job. A role's tier override beats its own
// tier, and its timeout override beats the tier's.
func Resolve(role Role, h config.Harness, cfg config.Config) (Resolved, error) {
	if !h.Valid() {
		return Resolved{}, &Error{fmt.Sprintf("role %s: unknown harness %q (%s)", role.Name, h, config.JoinNames(config.Harnesses))}
	}
	o := cfg.Roles[role.Name]
	tier := role.Tier
	if o.Tier != "" {
		tier = o.Tier
	}
	if !slices.Contains([]config.Tier{config.High, config.Medium, config.Low}, tier) {
		return Resolved{}, &Error{fmt.Sprintf("role %s: unknown tier %q (high, medium, low)", role.Name, tier)}
	}
	timeout := cfg.TimeoutsMin[tier]
	if o.TimeoutMin > 0 {
		timeout = o.TimeoutMin
	}
	return Resolved{Harness: h, Model: cfg.Models[h][tier], TimeoutMin: timeout}, nil
}

// Env is the environment an agent on harness h needs on top of the
// factory's own. Claude's Bash tool allows a command 10 min at most, which
// would kill a blocking `factory spawn` and orphan its child: the ceiling
// becomes the longest timeout cfg gives any role. The 2 min default stays,
// so a hung command is still cut off; the agent asks for more on the spawn.
func Env(h config.Harness, cfg config.Config) map[string]string {
	longest := 0
	for _, m := range cfg.TimeoutsMin {
		longest = max(longest, m)
	}
	for _, o := range cfg.Roles {
		longest = max(longest, o.TimeoutMin)
	}
	if h != config.Claude || longest == 0 {
		return nil
	}
	ms := strconv.Itoa(longest * 60 * 1000)
	return map[string]string{"BASH_MAX_TIMEOUT_MS": ms}
}

// TaskContext is what a role's task prompt names.
type TaskContext struct {
	Job        job.Job
	Paths      job.Paths
	Assignment string
	Output     string
	Inputs     []string
	// Target is the URL of the app to test; "" for roles that have none.
	Target string
}

// TaskPrompt is the first message an agent gets. Every path is absolute.
func TaskPrompt(c TaskContext) string {
	j := c.Job
	docs := make([]string, len(job.DocKinds))
	for i, k := range job.DocKinds {
		docs[i] = k + "=" + c.Paths.Doc(k)
	}
	lines := []string{
		"Job: " + j.ID,
		"Request: " + j.Feature,
		"Worktree: " + j.Worktree + " (your working directory)",
		"Job folder: " + c.Paths.JobDir,
		fmt.Sprintf("Cycle: %d  Trip: %d", j.Cycle, j.Trip),
		"Base: " + j.Base,
		"Docs: " + strings.Join(docs, ", "),
		"Assignment: " + c.Assignment,
		"Output: " + c.Output,
	}
	if len(c.Inputs) > 0 {
		lines = append(lines, "Inputs: "+strings.Join(c.Inputs, ", "))
	}
	if c.Target != "" {
		lines = append(lines, "Target: "+c.Target)
	}
	return strings.Join(lines, "\n")
}
