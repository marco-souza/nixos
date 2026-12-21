// Package driver runs a job: it steps through the stages, starts the agents,
// routes each outcome through the state machine and keeps the PR in sync.
package driver

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// Result is where Run left the job.
type Result string

// The results of Run.
const (
	Waiting   Result = "waiting"
	Done      Result = "done"
	Discarded Result = "discarded"
)

// run is the driver's state for one job. The job is guarded by mu; the rest
// is read-only. Agents wait in their own goroutines, so every change to the
// job goes through update.
type run struct {
	repo  string
	paths job.Paths
	cfg   config.Config
	deps  deps.Deps

	mu  sync.Mutex
	job job.Job
}

// newRun loads the job and the repo's config.
func newRun(repo, id string, d deps.Deps) (*run, error) {
	paths := job.NewPaths(repo, id)
	if _, err := os.Stat(paths.JobFile); err != nil {
		return nil, fmt.Errorf("no job %s in %s: %w", id, paths.JobsDir, err)
	}
	cfg, err := config.Load(repo)
	if err != nil {
		return nil, err
	}
	j, err := job.Load(paths.JobFile)
	if err != nil {
		return nil, err
	}
	return &run{repo: repo, paths: paths, cfg: cfg, deps: d, job: j}, nil
}

// update changes the job under the lock and saves it.
func (r *run) update(fn func(j *job.Job)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.job)
	return job.Save(r.paths.JobFile, &r.job, r.deps.Now())
}

// snapshot is a copy of the job that no other goroutine changes.
func (r *run) snapshot() job.Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job.Clone()
}

// note writes one line to activity.log and to the driver's output.
func (r *run) note(line string) {
	_ = job.AppendActivity(r.paths.ActivityLog, line, r.deps.Now())
	r.deps.Log(r.job.ID + ": " + line)
}

// reportStatus emits Rex's standard terminal status sequence only inside a
// Rex block; ordinary CLI output and logs stay clean.
func (r *run) reportStatus(state, message string) {
	if os.Getenv("REX_BLOCK") == "" {
		return
	}
	message = strings.Map(func(ch rune) rune {
		if ch < 0x20 || ch >= 0x7f && ch <= 0x9f {
			return -1
		}
		return ch
	}, message)
	encoded := base64.StdEncoding.EncodeToString([]byte(message))
	r.deps.Log(fmt.Sprintf("\x1b]7501;state=%s:app=factory:id=%s:msg=%s\x1b\\", state, r.snapshot().ID, encoded))
}

func (r *run) limits() machine.Limits {
	return machine.Limits{MaxTrips: r.cfg.MaxTrips, MaxDiscoveryLoops: r.cfg.MaxDiscoveryLoops}
}

// Run runs the job until it waits on the human, is done or is discarded.
func Run(ctx context.Context, repo, id string, d deps.Deps) (Result, error) {
	r, err := newRun(repo, id, d)
	if err != nil {
		return "", err
	}
	release, err := job.Acquire(r.paths.JobDir, os.Getpid())
	if err != nil {
		return "", err
	}
	defer release()
	r.reportStatus("working", "Running the "+string(r.snapshot().Stage)+" checkpoint.")
	if err := r.stopLeftovers(); err != nil {
		r.reportStatus("error", ui.Headline(err.Error()))
		return "", err
	}
	moved := false
	for {
		if err := r.applyQueuedFeedback(ctx); err != nil {
			r.reportStatus("error", ui.Headline(err.Error()))
			return "", err
		}
		if err := r.resetProofsForNewCycle(ctx); err != nil {
			r.reportStatus("error", ui.Headline(err.Error()))
			return "", err
		}
		if machine.IsWaiting(r.snapshot()) {
			break
		}
		if err := r.step(ctx); err != nil {
			if ctx.Err() != nil {
				r.reportStatus("idle", "Driver interrupted; completed checkpoints are preserved.")
			} else {
				r.reportStatus("error", ui.Headline(err.Error()))
			}
			return "", err
		}
		moved = true
	}
	return r.stop(ctx, moved), nil
}

var queuedFeedbackName = regexp.MustCompile(`^feedback-(\d+)\.md$`)

func (r *run) applyQueuedFeedback(ctx context.Context) error {
	entries, err := os.ReadDir(r.paths.FeedbackQueueDir())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	type queued struct {
		k    int
		file string
	}
	var pending []queued
	for _, entry := range entries {
		m := queuedFeedbackName.FindStringSubmatch(entry.Name())
		if entry.IsDir() || m == nil {
			continue
		}
		k, err := strconv.Atoi(m[1])
		if err == nil {
			pending = append(pending, queued{k, filepath.Join(r.paths.FeedbackQueueDir(), entry.Name())})
		}
	}
	slices.SortFunc(pending, func(a, b queued) int { return a.k - b.k })
	j := r.snapshot()
	var active []queued
	for _, q := range pending {
		if q.k <= j.FeedbackCount {
			_ = os.Remove(q.file) // a previous save committed before cleanup
			continue
		}
		active = append(active, q)
	}
	if len(active) == 0 {
		return nil
	}
	var parts []string
	last := j.FeedbackCount
	for _, q := range active {
		data, err := os.ReadFile(q.file)
		if err != nil {
			return err
		}
		parts = append(parts, strings.TrimSpace(string(data)))
		last = max(last, q.k)
	}
	file := r.paths.Feedback(last)
	text := strings.Join(parts, "\n\n---\n\n") + "\n"
	if err := writeAtomic(file, []byte(text)); err != nil {
		return err
	}
	if j.PR != "" {
		isDraft, err := r.deps.GH.IsDraft(ctx, j.PR)
		if err != nil {
			return err
		}
		if !isDraft {
			if err := r.deps.GH.ToDraft(ctx, j.PR); err != nil {
				return err
			}
		}
	}
	next, err := machine.Apply(j, machine.Command{Kind: machine.CmdFeedback, File: file}, r.deps.Now())
	if err != nil {
		return err
	}
	next.FeedbackCount = last
	next.Running = []string{}
	if err := r.update(func(current *job.Job) { *current = next }); err != nil {
		return err
	}
	for _, q := range active {
		_ = os.Remove(q.file)
	}
	fresh, err := job.Load(r.paths.JobFile)
	if err != nil {
		return err
	}
	if err := r.update(func(current *job.Job) { current.PendingFeedback = fresh.PendingFeedback }); err != nil {
		return err
	}
	r.note(fmt.Sprintf("applied %d queued feedback item(s) at a safe checkpoint", len(active)))
	r.updatePR(ctx)
	return nil
}

func (r *run) resetProofsForNewCycle(ctx context.Context) error {
	j := r.snapshot()
	if j.ProofCycle >= j.Cycle {
		return nil
	}
	entries, err := os.ReadDir(r.paths.ProofDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(r.paths.ProofDir, entry.Name())); err != nil {
			return err
		}
	}
	if err := r.update(func(current *job.Job) { current.ProofCycle = current.Cycle }); err != nil {
		return err
	}
	r.note(fmt.Sprintf("cleared old proof for cycle %d; new evidence is required", j.Cycle))
	r.updatePR(ctx)
	return nil
}

func writeAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // file is under the validated job folder
		return err
	}
	return os.Rename(tmp, file)
}

// step runs the current stage, routes its outcome, saves, logs and updates
// the PR. A cancelled ctx aborts the step without routing or saving.
func (r *run) step(ctx context.Context) error {
	from := r.snapshot().Stage
	if err := r.enterVisit(); err != nil {
		return err
	}
	effect, ok := stages[from]
	if !ok {
		return fmt.Errorf("stage %s has no effect to run", from)
	}
	o, err := effect(ctx, r)
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	if err != nil {
		// A git, gh, hook or config error stops the job for the human with the exact message.
		o = machine.Outcome{Kind: machine.OutcomeFailed, Stage: from, Reason: err.Error()}
	}
	next, err := machine.Route(r.snapshot(), o, r.limits(), r.deps.Now())
	if err != nil {
		return err
	}
	if err := r.update(func(j *job.Job) { *j = next }); err != nil {
		return err
	}
	r.note(string(from) + " → " + string(next.Stage) + detail(o, next))
	r.updatePR(ctx)
	return nil
}

// stop tells the human where the job is and says what comes next.
func (r *run) stop(ctx context.Context, moved bool) Result {
	j := r.snapshot()
	switch j.Stage {
	case job.StageDiscarded:
		r.reportStatus("idle", "Job discarded.")
		return Discarded
	case job.StageDone:
		line := j.ID + ": done"
		if j.PR != "" {
			line += " " + j.PR
		}
		r.deps.Log(line)
		r.reportStatus("done", "Human review approved; Factory did not merge the PR.")
		return Done
	}
	why := ui.WhatFor(j)
	if why == "" {
		why = string(j.Stage)
	}
	if moved {
		r.deps.Notify(ctx, j.ID+" needs you", why)
	}
	r.deps.Log(j.ID + ": " + why)
	r.reportStatus("blocked", why)
	if j.Stage == job.StageNeedsHuman && j.WaitingFor == job.WaitFailure && j.Reason != "" {
		// A background driver's log is all there is: keep the whole reason in it.
		r.deps.Log(j.ID + ": " + j.Reason)
	}
	if hint := ui.NextHint(j); hint != "" {
		r.deps.Log(j.ID + ": next: " + hint)
	}
	return Waiting
}

// stopLeftovers stops agents a dead driver left running; they would race the
// ones this driver starts.
func (r *run) stopLeftovers() error {
	j := r.snapshot()
	if len(j.Running) == 0 {
		return nil
	}
	for _, w := range j.Running {
		wasAlive := r.deps.Spawner.IsAlive(j.ID, w)
		r.deps.Spawner.Kill(j.ID, w)
		if r.deps.Spawner.IsAlive(j.ID, w) {
			return fmt.Errorf("cannot confirm worker %s stopped; refusing to start a duplicate", w)
		}
		if wasAlive {
			r.note("stopped " + w + ", left running by an earlier driver")
		}
	}
	return r.update(func(j *job.Job) { j.Running = []string{} })
}

// detail is ` (verdicts or reason)` for a transition line.
func detail(o machine.Outcome, next job.Job) string {
	var parts []string
	switch {
	case o.Kind == machine.OutcomeFailed:
		parts = append(parts, ui.Headline(o.Reason))
	case o.Stage == job.StageGateway:
		parts = append(parts, string(next.Circuit)+": "+next.CircuitReason)
	case o.Stage == job.StageReview || o.Stage == job.StageValidation:
		if n := len(next.Trips); n > 0 {
			rec := next.Trips[n-1].Reviews
			if o.Stage == job.StageValidation {
				rec = next.Trips[n-1].Validations
			}
			parts = append(parts, verdicts(rec))
		}
	case o.Verdict == "PROMOTE" || o.Verdict == "REPLAN":
		parts = append(parts, o.Verdict+": "+ui.Headline(o.Reason))
	case o.Verdict != "":
		if o.ReworkStep != "" {
			parts = append(parts, o.Verdict+" "+string(o.ReworkStep))
		} else {
			parts = append(parts, o.Verdict)
		}
	case o.HumanQuestions:
		parts = append(parts, "questions for the human")
	}
	if o.Kind == machine.OutcomeDone && next.Stage == job.StageNeedsHuman && next.Reason != "" {
		parts = append(parts, ui.Headline(next.Reason))
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

// verdicts sums up a trip's reviews or validations, odd ones first.
func verdicts(rec map[string]string) string {
	if len(rec) == 0 {
		return ""
	}
	keys := make([]string, 0, len(rec))
	for k := range rec {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var odd []string
	for _, k := range keys {
		if rec[k] != "PASS" {
			odd = append(odd, k+" "+rec[k])
		}
	}
	switch {
	case len(odd) == 0:
		return "all PASS"
	case len(odd) < len(keys):
		return strings.Join(odd, ", ") + ", others PASS"
	}
	return strings.Join(odd, ", ")
}

// existingDocs is the repo-relative path of every job doc that exists.
func (r *run) existingDocs() []string {
	var docs []string
	for _, k := range job.DocKinds {
		p := r.paths.Doc(k)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		rel, err := filepath.Rel(r.repo, p)
		if err != nil {
			continue
		}
		docs = append(docs, filepath.ToSlash(rel))
	}
	return docs
}

// updatePR refreshes the PR's status block and an escalation's decision
// section on every transition. It is cosmetic: a failure is noted, never
// fatal.
func (r *run) updatePR(ctx context.Context) {
	j := r.snapshot()
	if j.PR == "" {
		return
	}
	if err := r.writePRBody(ctx, j); err != nil {
		r.note("PR status update failed: " + ui.Headline(err.Error()))
	}
}

func (r *run) writePRBody(ctx context.Context, j job.Job) error {
	body, err := r.deps.GH.ViewBody(ctx, j.PR)
	if err != nil {
		return err
	}
	body = ui.MergeStatus(strings.TrimRight(body, " \t\r\n"), ui.RenderStatus(j, r.cfg, r.existingDocs()))
	file := filepath.Join(r.paths.JobDir, "pr-body.md")
	text := strings.TrimRight(ui.MergeDecision(body, r.decision(j)), " \t\r\n") + "\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return err
	}
	return r.deps.GH.EditBody(ctx, j.PR, file)
}

// decision is what a pause asks the human, for the top of the PR body; ""
// when the job is not paused. A failure shows its full reason, fenced. The
// review after validation also asks what the build judge held back.
func (r *run) decision(j job.Job) string {
	if j.Stage == job.StageHumanReview && j.HeldEscalation {
		j.Stage, j.WaitingFor, j.CapHit = job.StageNeedsHuman, job.WaitEscalation, ""
	}
	if j.Stage != job.StageNeedsHuman {
		return ""
	}
	const head = "## ⏸ Needs your decision"
	switch j.WaitingFor {
	case job.WaitFailure:
		if j.Reason == "" {
			return ""
		}
		return head + "\n\n" + fence(j.Reason)
	case job.WaitEscalation:
	default:
		return ""
	}
	where := func(file string) string {
		if file == "" {
			return "the trip folder"
		}
		if rel, err := filepath.Rel(r.repo, file); err == nil {
			return rel
		}
		return file
	}
	if j.CapHit == job.CapEnv {
		return head + "\n\nQA environment failed twice; validators' evidence: " + where(j.ReasonFile)
	}
	file := j.QuestionsFile
	if file == "" {
		file = j.ReasonFile
	}
	var questions string
	if file != "" {
		if data, err := os.ReadFile(file); err == nil {
			questions = questionsOf(string(data))
		}
	}
	if questions == "" {
		questions = "See " + where(file) + "."
	}
	return head + "\n\n" + questions
}

// fence wraps text in a code fence longer than any run of backticks in it.
func fence(text string) string {
	n, run := 3, 0
	for _, c := range text {
		if c == '`' {
			run++
			n = max(n, run+1)
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", n)
	return f + "text\n" + text + "\n" + f
}

// questionsOf is the body of a judge file's `## Questions` section.
func questionsOf(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	at := slices.IndexFunc(lines, func(l string) bool {
		return strings.TrimRight(strings.TrimSuffix(strings.TrimRight(l, " \t"), ":"), " \t") == "## Questions"
	})
	if at < 0 {
		return ""
	}
	rest := lines[at+1:]
	if end := slices.IndexFunc(rest, func(l string) bool { return strings.HasPrefix(l, "## ") }); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(strings.Join(rest, "\n"))
}
