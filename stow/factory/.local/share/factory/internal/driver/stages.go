package driver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/handoff"
	"github.com/marco-souza/nixos/stow/factory/internal/harness"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// stage is the effect of a stage. A returned error fails the stage with its
// message as the reason.
type stage func(ctx context.Context, r *run) (machine.Outcome, error)

// stages is the effect of every stage the driver runs; waiting stages have none.
var stages = map[job.Stage]stage{
	job.StageRequirements:    requirements,
	job.StagePreflight:       preflight,
	job.StageGateway:         gateway,
	job.StageReport:          report,
	job.StageLead:            lead,
	job.StageTechDiscovery:   techDiscovery,
	job.StageDesign:          design,
	job.StageDiscoveryReview: discoveryReview,
	job.StagePlanning:        planning,
	job.StageBuild:           build,
	job.StageShortVerify:     shortVerify,
	job.StageReview:          review,
	job.StageBuildJudge:      buildJudge,
	job.StageTestPlanning:    testPlanning,
	job.StageRebase:          rebase,
	job.StageQAWait:          qaWait,
	job.StageValidation:      validation,
	job.StageValidationJudge: validationJudge,
	job.StageFinalize:        finalize,
}

func done(st job.Stage) machine.Outcome { return machine.Outcome{Kind: machine.OutcomeDone, Stage: st} }

func failed(st job.Stage, reason string) machine.Outcome {
	return machine.Outcome{Kind: machine.OutcomeFailed, Stage: st, Reason: reason}
}

func firstProblem(rs []agentResult) string {
	for _, r := range rs {
		if !r.OK {
			return r.Problem
		}
	}
	return ""
}

func readFile(file string) (string, error) {
	data, err := os.ReadFile(file)
	return string(data), err
}

func (r *run) localURL(i int) string {
	return "http://localhost:" + strconv.Itoa(5100+10*r.snapshot().Slot+i)
}

func (r *run) tripDir() string { return r.paths.TripDir(len(r.snapshot().Trips)) }

// tripFiles are the files of the current trip's folder that match, sorted.
func (r *run) tripFiles(match func(name string) bool) []string {
	dir := r.tripDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, e := range entries {
		if match(e.Name()) {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files
}

// setTrip changes the current trip record.
func (r *run) setTrip(fn func(t *job.TripRecord)) error {
	return r.update(func(j *job.Job) {
		if n := len(j.Trips); n > 0 {
			fn(&j.Trips[n-1])
		}
	})
}

// browserTarget is the local dev server URL of a browser role, "" for any
// other: browser builders and reviewers get their own, as QA lags behind the
// branch until qa-wait.
func (r *run) browserTarget(role string, i int) (string, error) {
	rl, err := harness.LoadRole(r.deps.Roles, role)
	if err != nil {
		return "", err
	}
	if rl.Browser {
		return r.localURL(i), nil
	}
	return "", nil
}

func (r *run) push(ctx context.Context, force bool) error {
	j := r.snapshot()
	return r.deps.Git.Push(ctx, j.Worktree, j.Branch, force)
}

// writeDoc spawns the role that writes a doc and checks its output. The doc
// stays in the job folder: it is never committed.
func (r *run) writeDoc(ctx context.Context, role string, kind handoff.Kind, assignment string, inputs []string) (agentResult, error) {
	rs, err := r.spawn(ctx, []agentSpec{{Role: role, Kind: kind, Output: r.out(kind, ""), Assignment: assignment, Inputs: inputs}})
	if err != nil {
		return agentResult{}, err
	}
	return rs[0], nil
}

// reworkInputs is the review a REWORK step answers: the latest one, when it
// said REWORK.
func (r *run) reworkInputs() []string {
	d := r.snapshot().Discovery
	if n := len(d); n > 0 && d[n-1].Verdict == "REWORK" {
		return []string{r.paths.DiscoveryReview(n)}
	}
	return nil
}

func present(files ...string) []string {
	return slices.DeleteFunc(slices.Clone(files), func(f string) bool { return f == "" })
}

// blockedLine is `blocked: <first line under ### Blocked>`, or the status
// line when there is no such section.
func blockedLine(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	at := -1
	for i, l := range lines {
		if strings.TrimSuffix(strings.TrimSpace(l), ":") == "### Blocked" {
			at = i
		}
	}
	if at >= 0 {
		for _, l := range lines[at+1:] {
			if strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "#") {
				return "blocked: " + strings.TrimSpace(l)
			}
		}
	}
	return "STATUS: BLOCKED"
}

// requirements: the grill wrote and checked the doc; this takes the
// deliverable it settled.
func requirements(_ context.Context, r *run) (machine.Outcome, error) {
	text, err := readFile(r.out(handoff.Requirements, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	d := handoff.ParseRequirements(text).Deliverable
	if err := r.update(func(j *job.Job) { j.Deliverable = d }); err != nil {
		return machine.Outcome{}, err
	}
	return done(job.StageRequirements), nil
}

// preflight checks every access the requirements list (connectors, logins,
// CLIs, accounts) before any long work. A missing access stops the job here.
func preflight(ctx context.Context, r *run) (machine.Outcome, error) {
	text, err := readFile(r.out(handoff.Requirements, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	if len(handoff.ParseRequirements(text).Access) == 0 {
		return done(job.StagePreflight), nil
	}
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: "access-checker", Kind: handoff.Access, Output: r.out(handoff.Access, ""), NoResume: true,
		Assignment: `Check every item under "## Access" in the requirements doc.`,
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StagePreflight, res.Problem), nil
	}
	if res.Verdict == "BLOCKED" {
		return failed(job.StagePreflight, "access-checker: "+blockedLine(res.Text)), nil
	}
	return done(job.StagePreflight), nil
}

// gateway routes a confirmed PR job and records the short reason.
func gateway(ctx context.Context, r *run) (machine.Outcome, error) {
	output := r.out(handoff.Gateway, "")
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: "gateway", Kind: handoff.Gateway, Output: output,
		Inputs:     []string{r.out(handoff.Requirements, "")},
		Assignment: "Choose the short or long circuit for the confirmed requirements. Record the route and concise reason.",
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageGateway, res.Problem), nil
	}
	decision, err := handoff.ParseRoute(res.Text)
	if err != nil {
		return machine.Outcome{}, err
	}
	return machine.Outcome{Kind: machine.OutcomeDone, Stage: job.StageGateway, Circuit: decision.Circuit, RouteReason: decision.Reason}, nil
}

// lead combines discovery, design and planning into one checkpoint and one
// agent handoff for the long circuit.
func lead(ctx context.Context, r *run) (machine.Outcome, error) {
	output := r.out(handoff.Spec, "")
	assignment := fmt.Sprintf(`Read the confirmed requirements and do discovery, design and planning in one pass; Write the discovery to %s, the design to %s, and the task spec to %s. Do not ask about routing. Any unresolved scope question belongs under "## Questions for the human" in the design; do not change confirmed scope.`,
		r.paths.Doc("tech-discovery"), r.paths.Doc("design"), output)
	inputs := present(r.out(handoff.Requirements, ""), r.snapshot().ReasonFile)
	if r.snapshot().ReasonFile != "" {
		assignment += " Revise the existing plan to account for the additional Input."
	}
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: "lead", Kind: handoff.Spec, Output: output,
		Inputs: inputs, Assignment: assignment,
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageLead, res.Problem), nil
	}
	var design string
	for _, kind := range []handoff.Kind{handoff.TechDiscovery, handoff.Design} {
		text, err := readFile(r.out(kind, ""))
		if err != nil {
			return failed(job.StageLead, fmt.Sprintf("lead did not write %s: %v", kind, err)), nil
		}
		if c := handoff.CheckOutput(kind, text, r.cfg); !c.OK {
			return failed(job.StageLead, fmt.Sprintf("%s: %s", kind, c.Problem)), nil
		}
		if kind == handoff.Design {
			design = text
		}
	}
	if handoff.HasHumanQuestions(design) {
		return machine.Outcome{Kind: machine.OutcomeDone, Stage: job.StageLead, HumanQuestions: true, QuestionsFile: r.out(handoff.Design, "")}, nil
	}
	return done(job.StageLead), nil
}

// shortVerify accepts only explicit acceptance evidence and a passing check
// recorded by the implementation agent.
func shortVerify(ctx context.Context, r *run) (machine.Outcome, error) {
	requirements, err := readFile(r.out(handoff.Requirements, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	build, err := readFile(r.out(handoff.Build, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	instructions := ""
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		data, err := os.ReadFile(filepath.Join(r.repo, name))
		if err == nil {
			instructions = string(data)
			break
		}
		if !os.IsNotExist(err) {
			return machine.Outcome{}, err
		}
	}
	if c := handoff.CheckShortBuild(requirements, build, handoff.RequiredChecks(instructions)...); !c.OK {
		return failed(job.StageShortVerify, c.Problem), nil
	}
	proof, err := proofFiles(r.paths.ProofDir)
	if err != nil && !os.IsNotExist(err) {
		return machine.Outcome{}, err
	}
	if gaps := ui.ProofCoverage(handoff.RequirementsCriteria(requirements), proof); len(gaps) > 0 {
		return failed(job.StageShortVerify, fmt.Sprintf("missing proof for acceptance criteria %v", gaps)), nil
	}
	clean, err := r.deps.Git.Clean(ctx, r.snapshot().Worktree)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !clean {
		return failed(job.StageShortVerify, "implementation left uncommitted changes; commit them and rerun the short checks"), nil
	}
	ahead, err := r.deps.Git.Ahead(ctx, r.snapshot().Worktree, r.snapshot().Base)
	if err != nil {
		return machine.Outcome{}, err
	}
	if ahead == 0 {
		return failed(job.StageShortVerify, "short implementation has no commit to publish"), nil
	}
	return done(job.StageShortVerify), nil
}

// report is a report job's one work step: no code, no branch pushed, no PR.
// Feedback comes back here.
func report(ctx context.Context, r *run) (machine.Outcome, error) {
	inputs := present(r.snapshot().ReasonFile)
	assignment := "Do what the requirements doc asks for and write the report."
	if len(inputs) > 0 {
		assignment = "Revise the report for the feedback in Inputs."
	}
	rs, err := r.spawn(ctx, []agentSpec{{Role: "reporter", Kind: handoff.Report, Output: r.out(handoff.Report, ""), Assignment: assignment, Inputs: inputs}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageReport, res.Problem), nil
	}
	if res.Verdict == "BLOCKED" {
		return failed(job.StageReport, "reporter: "+blockedLine(res.Text)), nil
	}
	return done(job.StageReport), nil
}

func techDiscovery(ctx context.Context, r *run) (machine.Outcome, error) {
	inputs := r.reworkInputs()
	assignment := "Explore the codebase for the request and write the tech discovery doc."
	if len(inputs) > 0 {
		assignment = "Rework the tech discovery doc as the discovery review in Inputs asks."
	}
	res, err := r.writeDoc(ctx, "tech-discoverer", handoff.TechDiscovery, assignment, inputs)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !res.OK {
		return failed(job.StageTechDiscovery, res.Problem), nil
	}
	return done(job.StageTechDiscovery), nil
}

func design(ctx context.Context, r *run) (machine.Outcome, error) {
	inputs := r.reworkInputs()
	assignment := "Write the design doc for the request."
	if len(inputs) > 0 {
		assignment = "Rework the design doc as the discovery review in Inputs asks."
	}
	res, err := r.writeDoc(ctx, "designer", handoff.Design, assignment, inputs)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !res.OK {
		return failed(job.StageDesign, res.Problem), nil
	}
	o := done(job.StageDesign)
	if handoff.HasHumanQuestions(res.Text) {
		o.HumanQuestions = true
		o.QuestionsFile = r.out(handoff.Design, "")
	}
	return o, nil
}

func discoveryReview(ctx context.Context, r *run) (machine.Outcome, error) {
	output := r.out(handoff.DiscoveryReview, "")
	n := len(r.snapshot().Discovery) + 1
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: "discovery-reviewer", Kind: handoff.DiscoveryReview, Output: output,
		Assignment: fmt.Sprintf("Review the discovery docs against the request and the repo (review %d).", n),
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageDiscoveryReview, res.Problem), nil
	}
	v, err := handoff.ParseDiscoveryReview(res.Text)
	if err != nil {
		return machine.Outcome{}, err
	}
	o := done(job.StageDiscoveryReview)
	o.Verdict = v.Verdict
	o.ReworkStep = job.Stage(v.Step)
	if v.Verdict == "ASK" {
		o.QuestionsFile = output
	}
	return o, nil
}

func planning(ctx context.Context, r *run) (machine.Outcome, error) {
	inputs := present(r.snapshot().ReasonFile)
	assignment := "Write the spec: numbered acceptance criteria, tasks with a specialist each, the review lenses and the run order."
	if len(inputs) > 0 {
		assignment = "Revise the spec for the Inputs. When they change what the human wants, also amend the requirements and design docs and name the Inputs file there."
	}
	res, err := r.writeDoc(ctx, "planner", handoff.Spec, assignment, inputs)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !res.OK {
		return failed(job.StagePlanning, res.Problem), nil
	}
	return done(job.StagePlanning), nil
}

// shortBuild is one builder, with no planning, reviewer or judge handoff.
func shortBuild(ctx context.Context, r *run) (machine.Outcome, error) {
	output := r.out(handoff.Build, "")
	role := "builder-general"
	target, err := r.browserTarget(role, 0)
	if err != nil {
		return machine.Outcome{}, err
	}
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: role, Kind: handoff.Build, Output: output, Target: target, NoResume: true,
		Inputs:     present(r.out(handoff.Requirements, ""), r.snapshot().ReasonFile),
		Assignment: "Short job: implement the confirmed requirements in Inputs in one pass. Run repo-required checks, capture proof for every requirement, commit the change, and record evidence in this output. If the work reveals material risk or needs design, do not code; report STATUS: PROMOTE with a reason.",
		Check:      handoff.CheckShortBuildOutput,
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageBuild, res.Problem), nil
	}
	if res.Verdict == "BLOCKED" {
		return failed(job.StageBuild, "builder-general: "+blockedLine(res.Text)), nil
	}
	o := done(job.StageBuild)
	o.Verdict = "READY"
	if res.Verdict == "PROMOTE" {
		o.Verdict = "PROMOTE"
		o.Reason = handoff.PromotionReason(res.Text)
		o.ReasonFile = output
	}
	return o, nil
}

// build executes the plan's serial tasks and isolated parallel waves. Long
// jobs publish a draft at the first reviewable push.
func build(ctx context.Context, r *run) (machine.Outcome, error) {
	if r.snapshot().Circuit == job.CircuitShort {
		return shortBuild(ctx, r)
	}
	specText, err := readFile(r.out(handoff.Spec, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	plan := handoff.ParsePlan(specText)
	for _, task := range plan.Tasks {
		if !slices.Contains(handoff.Specialists, task.Specialist) {
			r.note(fmt.Sprintf("%s: unknown specialist %q → %s", task.ID, task.Specialist, handoff.BuilderFor(task.Specialist)))
		}
	}
	parallel := slices.ContainsFunc(plan.Waves, func(wave []string) bool { return len(wave) > 1 })
	if parallel {
		return buildWaves(ctx, r, plan)
	}
	for _, id := range plan.Run {
		if alreadyBuilt(r.snapshot(), id) {
			r.note("skip " + id + ": already built")
			continue
		}
		outcome, err := buildTask(ctx, r, id, specialistFor(plan, id), r.out(handoff.Build, ""))
		if err != nil || outcome.Kind == machine.OutcomeFailed {
			return outcome, err
		}
	}
	if err := cleanupWorkers(ctx, r); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.push(ctx, false); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.ensurePR(ctx); err != nil {
		return machine.Outcome{}, err
	}
	if j := r.snapshot(); j.PR == "" {
		return failed(job.StageBuild, fmt.Sprintf("build made no commits ahead of %s: nothing to open a PR for", j.Base)), nil
	}
	return done(job.StageBuild), nil
}

func specialistFor(plan handoff.Plan, id string) string {
	for _, task := range plan.Tasks {
		if task.ID == id {
			return task.Specialist
		}
	}
	return "general"
}

func alreadyBuilt(j job.Job, id string) bool {
	return len(j.Trips) > 0 && slices.Contains(j.Trips[len(j.Trips)-1].Built, id)
}

func buildCheck(id string, cfg config.Config) func(string) handoff.Check {
	section := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(id) + `\b`)
	return func(text string) handoff.Check {
		c := handoff.CheckOutput(handoff.Build, text, cfg)
		if !c.OK || section.MatchString(text) {
			return c
		}
		return handoff.Check{Problem: fmt.Sprintf("no %q section", "## "+id)}
	}
}

func buildTask(ctx context.Context, r *run, id, specialist, output string) (machine.Outcome, error) {
	j := r.snapshot()
	before, err := r.deps.Git.Head(ctx, j.Worktree)
	if err != nil {
		return machine.Outcome{}, err
	}
	role := handoff.BuilderFor(specialist)
	target, err := r.browserTarget(role, 0)
	if err != nil {
		return machine.Outcome{}, err
	}
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: role, Kind: handoff.Build, Output: output, Assignment: "Task " + id,
		Target: target, Check: buildCheck(id, r.cfg), NoResume: true,
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageBuild, res.Problem), nil
	}
	if res.Verdict == "BLOCKED" {
		return failed(job.StageBuild, fmt.Sprintf("%s: %s %s", role, id, blockedLine(res.Text))), nil
	}
	after, err := r.deps.Git.Head(ctx, j.Worktree)
	if err != nil {
		return machine.Outcome{}, err
	}
	if after == before {
		return failed(job.StageBuild, fmt.Sprintf("task %s produced no commit", id)), nil
	}
	if err := r.setTrip(func(t *job.TripRecord) { t.Built = append(t.Built, id) }); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.push(ctx, false); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.ensurePR(ctx); err != nil {
		return machine.Outcome{}, err
	}
	return done(job.StageBuild), nil
}

func buildWaves(ctx context.Context, r *run, plan handoff.Plan) (machine.Outcome, error) {
	for _, wave := range plan.Waves {
		var pending []string
		for _, id := range wave {
			if alreadyBuilt(r.snapshot(), id) {
				r.note("skip " + id + ": already built")
			} else {
				pending = append(pending, id)
			}
		}
		switch len(pending) {
		case 0:
			continue
		case 1:
			outcome, err := buildTask(ctx, r, pending[0], specialistFor(plan, pending[0]), r.out(handoff.Build, ""))
			if err != nil || outcome.Kind == machine.OutcomeFailed {
				return outcome, err
			}
		default:
			outcome, err := buildParallelWave(ctx, r, plan, pending)
			if err != nil || outcome.Kind == machine.OutcomeFailed || outcome.Verdict == "REPLAN" {
				return outcome, err
			}
		}
	}
	if err := cleanupWorkers(ctx, r); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.push(ctx, false); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.ensurePR(ctx); err != nil {
		return machine.Outcome{}, err
	}
	if j := r.snapshot(); j.PR == "" {
		return failed(job.StageBuild, fmt.Sprintf("build made no commits ahead of %s: nothing to open a PR for", j.Base)), nil
	}
	return done(job.StageBuild), nil
}

const maxParallelWorkers = 3

func buildParallelWave(ctx context.Context, r *run, plan handoff.Plan, ids []string) (machine.Outcome, error) {
	j := r.snapshot()
	baseSHA, err := r.deps.Git.Head(ctx, j.Worktree)
	if err != nil {
		return machine.Outcome{}, err
	}
	cycleTrip := fmt.Sprintf("cycle-%d-trip-%d", j.Cycle, j.Trip)
	workers := filepath.Join(r.paths.JobDir, "workers", cycleTrip)
	specs := make([]agentSpec, len(ids))
	worktrees := make([]string, len(ids))
	outputs := make([]string, len(ids))
	for i, id := range ids {
		specialist := specialistFor(plan, id)
		role := handoff.BuilderFor(specialist)
		worktrees[i] = filepath.Join(workers, id)
		branch := fmt.Sprintf("factory-worker/%d-%d/%s/%s", j.Cycle, j.Trip, id, j.ID)
		if err := r.deps.Git.AddTaskWorktree(ctx, j.Worktree, worktrees[i], branch, baseSHA); err != nil {
			return machine.Outcome{}, err
		}
		outputs[i] = filepath.Join(r.tripDir(), "parallel-"+id+".md")
		target, err := r.browserTarget(role, i)
		if err != nil {
			return machine.Outcome{}, err
		}
		specs[i] = agentSpec{
			Role: role, Kind: handoff.Build, Output: outputs[i], Assignment: "Task " + id,
			Target: target, Worktree: worktrees[i], Key: role + "-" + id,
			Check: buildCheck(id, r.cfg),
		}
	}
	r.note("start isolated Rex workers for " + strings.Join(ids, ", "))
	results := make([]agentResult, len(specs))
	for start := 0; start < len(specs); start += maxParallelWorkers {
		end := min(start+maxParallelWorkers, len(specs))
		batch, err := r.spawn(ctx, specs[start:end])
		if err != nil {
			return machine.Outcome{}, err
		}
		copy(results[start:end], batch)
		if problem := firstProblem(batch); problem != "" {
			return failed(job.StageBuild, problem), nil
		}
		for i, result := range batch {
			if result.Verdict == "BLOCKED" {
				return failed(job.StageBuild, fmt.Sprintf("%s: %s %s", specs[start+i].Role, ids[start+i], blockedLine(result.Text))), nil
			}
		}
	}
	filesByTask := make(map[string][]string, len(ids))
	commitsByTask := make(map[string][]string, len(ids))
	owners := map[string]string{}
	for i, id := range ids {
		if results[i].Verdict == "BLOCKED" {
			return failed(job.StageBuild, fmt.Sprintf("%s: %s %s", specs[i].Role, id, blockedLine(results[i].Text))), nil
		}
		clean, err := r.deps.Git.Clean(ctx, worktrees[i])
		if err != nil {
			return machine.Outcome{}, err
		}
		if !clean {
			return failed(job.StageBuild, fmt.Sprintf("parallel task %s left uncommitted changes", id)), nil
		}
		workerHead, err := r.deps.Git.Head(ctx, worktrees[i])
		if err != nil {
			return machine.Outcome{}, err
		}
		base, err := r.deps.Git.MergeBase(ctx, j.Worktree, baseSHA, workerHead)
		if err != nil {
			return machine.Outcome{}, err
		}
		commitsByTask[id], err = r.deps.Git.Commits(ctx, worktrees[i], base)
		if err != nil {
			return machine.Outcome{}, err
		}
		if len(commitsByTask[id]) == 0 {
			return failed(job.StageBuild, fmt.Sprintf("parallel task %s produced no commit", id)), nil
		}
		filesByTask[id], err = r.deps.Git.ChangedFiles(ctx, worktrees[i], base)
		if err != nil {
			return machine.Outcome{}, err
		}
		for _, file := range filesByTask[id] {
			if other, ok := owners[file]; ok {
				return replanOverlap(r, other, id, file)
			}
			owners[file] = id
		}
	}
	buildFile := r.out(handoff.Build, "")
	for i, id := range ids {
		for _, sha := range commitsByTask[id] {
			present, err := r.deps.Git.ContainsCommit(ctx, j.Worktree, sha)
			if err != nil {
				return machine.Outcome{}, err
			}
			if !present {
				if err := r.deps.Git.CherryPick(ctx, j.Worktree, sha); err != nil {
					return replanConflict(r, id, err)
				}
			}
		}
		if err := mergeBuildSection(buildFile, id, results[i].Text); err != nil {
			return machine.Outcome{}, err
		}
		if err := r.setTrip(func(t *job.TripRecord) {
			if !slices.Contains(t.Built, id) {
				t.Built = append(t.Built, id)
			}
		}); err != nil {
			return machine.Outcome{}, err
		}
	}
	if err := r.push(ctx, false); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.ensurePR(ctx); err != nil {
		return machine.Outcome{}, err
	}
	return done(job.StageBuild), nil
}

func mergeBuildSection(file, id, text string) error {
	section := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(id) + `\b`)
	current, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if section.Match(current) {
		return nil
	}
	_, body, _ := strings.Cut(text, "\n")
	if len(current) == 0 {
		current = []byte("STATUS: READY\n")
	}
	merged := strings.TrimRight(string(current), " \t\r\n") + "\n\n" + strings.TrimSpace(body) + "\n"
	return writeAtomic(file, []byte(merged))
}

func cleanupWorkers(ctx context.Context, r *run) error {
	j := r.snapshot()
	cycleTrip := fmt.Sprintf("cycle-%d-trip-%d", j.Cycle, j.Trip)
	root := filepath.Join(r.paths.JobDir, "workers", cycleTrip)
	if err := r.deps.Git.RemoveWorktreesUnder(ctx, root); err != nil {
		return err
	}
	return os.RemoveAll(root)
}

func replanOverlap(r *run, first, second, file string) (machine.Outcome, error) {
	reason := fmt.Sprintf("parallel tasks %s and %s both changed %s; replan them as serial work", first, second, file)
	return writeReplan(r, reason)
}

func replanConflict(r *run, id string, cause error) (machine.Outcome, error) {
	return writeReplan(r, fmt.Sprintf("parallel task %s could not integrate cleanly: %s", id, ui.Headline(cause.Error())))
}

func writeReplan(r *run, reason string) (machine.Outcome, error) {
	file := filepath.Join(r.tripDir(), "parallel-conflict.md")
	if err := os.WriteFile(file, []byte(reason+"\n"), 0o600); err != nil {
		return machine.Outcome{}, err
	}
	r.note(reason + "; returning to the lead for a serial plan")
	o := done(job.StageBuild)
	o.Verdict, o.Reason, o.ReasonFile = "REPLAN", reason, file
	return o, nil
}

func review(ctx context.Context, r *run) (machine.Outcome, error) {
	specText, err := readFile(r.out(handoff.Spec, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	lenses := handoff.ParsePlan(specText).Lenses
	if err := r.setTrip(func(t *job.TripRecord) {
		t.Reviews = pending(lenses, t.Reviews)
	}); err != nil {
		return machine.Outcome{}, err
	}
	specs := make([]agentSpec, len(lenses))
	for i, lens := range lenses {
		role := "reviewer-" + lens
		target, err := r.browserTarget(role, i)
		if err != nil {
			return machine.Outcome{}, err
		}
		specs[i] = agentSpec{
			Role: role, Kind: handoff.Review, Output: r.out(handoff.Review, lens),
			Assignment: "Review the branch through the " + lens + " lens.", Target: target,
			OnResult: func(res agentResult) error {
				if !res.OK {
					return nil
				}
				return r.setTrip(func(t *job.TripRecord) { t.Reviews[lens] = res.Verdict })
			},
		}
	}
	rs, err := r.spawn(ctx, specs)
	if err != nil {
		return machine.Outcome{}, err
	}
	if p := firstProblem(rs); p != "" {
		return failed(job.StageReview, p), nil
	}
	return done(job.StageReview), nil
}

// pending is a verdict record with one entry per name: the old verdict, or
// "pending".
func pending(names []string, old map[string]string) map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[n] = "pending"
		if v, ok := old[n]; ok {
			m[n] = v
		}
	}
	return m
}

// judge runs a judge, whose verdict file holds the reasons and questions the
// machine needs.
func judge(ctx context.Context, r *run, st job.Stage, kind handoff.Kind, assignment string, inputs []string) (machine.Outcome, error) {
	output := r.out(kind, "")
	rs, err := r.spawn(ctx, []agentSpec{{Role: string(st), Kind: kind, Output: output, Assignment: assignment, Inputs: inputs}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(st, res.Problem), nil
	}
	o := done(st)
	o.Verdict = res.Verdict
	o.ReasonFile = output
	o.QuestionsFile = output
	return o, nil
}

var reviewFile = regexp.MustCompile(`^review-[^.]+\.md$`)

// validationFile matches a validator's file, not the judge's.
func validationFile(name string) bool {
	return validationNow.MatchString(name) && name != "validation-judge.md"
}

func buildJudge(ctx context.Context, r *run) (machine.Outcome, error) {
	return judge(ctx, r, job.StageBuildJudge, handoff.BuildJudge,
		fmt.Sprintf("Judge trip %d: weigh the reviews against the spec.", r.snapshot().Trip), r.tripFiles(reviewFile.MatchString))
}

func testPlanning(ctx context.Context, r *run) (machine.Outcome, error) {
	assignment := "Write the test plan: the cases and the validators to run. Enabled validators: " + strings.Join(r.cfg.Validators, ", ")
	res, err := r.writeDoc(ctx, "test-planner", handoff.TestPlan, assignment, nil)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !res.OK {
		return failed(job.StageTestPlanning, res.Problem), nil
	}
	return done(job.StageTestPlanning), nil
}

func rebase(ctx context.Context, r *run) (machine.Outcome, error) {
	j := r.snapshot()
	conflict, err := r.deps.Git.Rebase(ctx, j.Worktree, j.Base)
	if err != nil {
		return machine.Outcome{}, err
	}
	if conflict {
		r.note("rebase onto origin/" + j.Base + " conflicts; starting the resolver")
		// An earlier rebase.md can't count: the branch still conflicts.
		rs, err := r.spawn(ctx, []agentSpec{{
			Role: "resolver", Kind: handoff.Rebase, Output: r.out(handoff.Rebase, ""), NoResume: true,
			Assignment: fmt.Sprintf("Rebase %s onto origin/%s and resolve the conflicts without changing behaviour.", j.Branch, j.Base),
		}})
		if err != nil {
			return machine.Outcome{}, err
		}
		res := rs[0]
		if !res.OK {
			return failed(job.StageRebase, res.Problem), nil
		}
		if res.Verdict == "BLOCKED" {
			return failed(job.StageRebase, "resolver: "+blockedLine(res.Text)), nil
		}
	}
	if err := r.push(ctx, true); err != nil {
		return machine.Outcome{}, err
	}
	return done(job.StageRebase), nil
}

var (
	validationNow = regexp.MustCompile(`^validation-[^.]+\.md$`)
	envFile       = regexp.MustCompile(`\.env(\d+)\.md$`)
)

// moveValidationAside handles an ENV retry, which validates again in the same
// trip: it keeps the old files under `.env<k>.md` so resume does not reuse
// them.
func (r *run) moveValidationAside() error {
	dir := r.tripDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var current []string
	taken := map[string]bool{}
	for _, e := range entries {
		switch name := e.Name(); {
		case validationNow.MatchString(name):
			current = append(current, name)
		case envFile.MatchString(name):
			taken[name[strings.LastIndex(name, ".env"):]] = true
		}
	}
	if len(current) == 0 {
		return nil
	}
	k := 1
	for taken[".env"+strconv.Itoa(k)+".md"] {
		k++
	}
	for _, f := range current {
		to := strings.TrimSuffix(f, ".md") + ".env" + strconv.Itoa(k) + ".md"
		if err := os.Rename(filepath.Join(dir, f), filepath.Join(dir, to)); err != nil {
			return err
		}
	}
	if err := r.setTrip(func(t *job.TripRecord) { t.Validations = map[string]string{} }); err != nil {
		return err
	}
	r.note(fmt.Sprintf("moved this trip's validation files aside (.env%d.md) to validate again", k))
	return nil
}

func qaWait(ctx context.Context, r *run) (machine.Outcome, error) {
	if err := r.moveValidationAside(); err != nil {
		return machine.Outcome{}, err
	}
	// The QA env may be assigned some time after the PR opened.
	if err := r.qaURL(ctx); err != nil {
		return machine.Outcome{}, err
	}
	ready, err := r.waitQAReady(ctx)
	if err != nil {
		return machine.Outcome{}, err
	}
	if !ready {
		return failed(job.StageQAWait, fmt.Sprintf("QA env not ready after %d min", r.cfg.QAReadyTimeoutMin)), nil
	}
	return done(job.StageQAWait), nil
}

func validation(ctx context.Context, r *run) (machine.Outcome, error) {
	planText, err := readFile(r.out(handoff.TestPlan, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	kinds := handoff.ParseTestPlan(planText)
	if err := r.setTrip(func(t *job.TripRecord) { t.Validations = pending(kinds, t.Validations) }); err != nil {
		return machine.Outcome{}, err
	}
	qa := r.snapshot().QAURL
	specs := make([]agentSpec, len(kinds))
	for i, kind := range kinds {
		target := qa
		if target == "" {
			target = r.localURL(i)
		}
		specs[i] = agentSpec{
			Role: "validator-" + kind, Kind: handoff.Validation, Output: r.out(handoff.Validation, kind),
			Assignment: "Validate the branch against the test plan with the " + kind + " validator.", Target: target,
			OnResult: func(res agentResult) error {
				if !res.OK {
					return nil
				}
				return r.setTrip(func(t *job.TripRecord) { t.Validations[kind] = res.Verdict })
			},
		}
	}
	rs, err := r.spawn(ctx, specs)
	if err != nil {
		return machine.Outcome{}, err
	}
	if p := firstProblem(rs); p != "" {
		return failed(job.StageValidation, p), nil
	}
	return done(job.StageValidation), nil
}

func validationJudge(ctx context.Context, r *run) (machine.Outcome, error) {
	return judge(ctx, r, job.StageValidationJudge, handoff.ValidationJudge,
		fmt.Sprintf("Judge trip %d's validation.", r.snapshot().Trip), r.tripFiles(validationFile))
}

// finalize pushes the proof and marks a clean PR ready before waiting for review.
func finalize(ctx context.Context, r *run) (machine.Outcome, error) {
	j := r.snapshot()
	if j.Deliverable == job.DeliverReport {
		return done(job.StageFinalize), nil
	}
	if j.Circuit == job.CircuitShort {
		return finalizeShort(ctx, r, j)
	}
	if j.PR == "" {
		return failed(job.StageFinalize, "no pull request to finalize"), nil
	}
	sha, err := pushProof(ctx, r.deps.Exec, r.repo, r.paths.ProofDir, j.ID, filepath.Join(r.paths.RunDir, "proof.index"))
	if err != nil {
		return machine.Outcome{}, err
	}
	var proof []string
	if sha != "" {
		proof, err = proofFiles(r.paths.ProofDir)
		if err != nil {
			return machine.Outcome{}, err
		}
		sort.Strings(proof)
	}
	var inputs []string
	for _, f := range []string{"build.md", "validation-judge.md"} {
		if p := filepath.Join(r.tripDir(), f); fileExists(p) {
			inputs = append(inputs, p)
		}
	}
	title := "the title in the repo's convention"
	if r.cfg.PRTitle != "" {
		title = fmt.Sprintf("a short summary only: the factory formats the title as %q", r.cfg.PRTitle)
	}
	rs, err := r.spawn(ctx, []agentSpec{{
		Role: "summarizer", Kind: handoff.PR, Output: r.out(handoff.PR, ""), Inputs: inputs,
		Assignment: fmt.Sprintf(`Write the pull request: the first line is "# " and %s; then the body.`, title),
	}})
	if err != nil {
		return machine.Outcome{}, err
	}
	res := rs[0]
	if !res.OK {
		return failed(job.StageFinalize, res.Problem), nil
	}
	first, rest, _ := strings.Cut(res.Text, "\n")
	summary := strings.TrimSpace(strings.TrimPrefix(first, "#"))
	var criteria []int
	if text, err := readFile(r.out(handoff.Spec, "")); err == nil {
		criteria = handoff.ParsePlan(text).Criteria
	}
	gaps := ui.ProofCoverage(criteria, proof)
	j = r.snapshot()
	ready := j.Ready != nil && *j.Ready && len(gaps) == 0
	if !ready && j.Circuit != "" {
		return failed(job.StageFinalize, fmt.Sprintf("required gates are unresolved; PR remains a draft (missing proof: %v)", gaps)), nil
	}
	var parts []string
	if !ready {
		parts = append(parts, openSection(j, gaps))
	}
	parts = append(parts, strings.TrimSpace(rest))
	if sha != "" {
		nwo, err := r.deps.GH.NameWithOwner(ctx)
		if err != nil {
			return machine.Outcome{}, err
		}
		parts = append(parts, proofSection(nwo, sha, proof))
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	bodyFile := filepath.Join(r.paths.JobDir, "pr-body.md")
	if err := os.WriteFile(bodyFile, []byte(strings.Join(parts, "\n\n")+"\n"), 0o600); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.deps.GH.EditTitle(ctx, j.PR, r.prTitle(j, summary)); err != nil {
		return machine.Outcome{}, err
	}
	if err := r.deps.GH.EditBody(ctx, j.PR, bodyFile); err != nil {
		return machine.Outcome{}, err
	}
	if ready {
		isDraft, err := r.deps.GH.IsDraft(ctx, j.PR)
		if err != nil {
			return machine.Outcome{}, err
		}
		if isDraft {
			if err := r.deps.GH.Ready(ctx, j.PR); err != nil {
				return machine.Outcome{}, err
			}
		}
		r.note("PR ready for review: " + j.PR)
	} else {
		r.note("PR stays a draft: " + j.PR)
	}
	return done(job.StageFinalize), nil
}

func finalizeShort(ctx context.Context, r *run, j job.Job) (machine.Outcome, error) {
	if j.Ready == nil || !*j.Ready {
		return failed(job.StageFinalize, "short circuit checks have not passed; PR was not opened"), nil
	}
	if err := r.push(ctx, false); err != nil {
		return machine.Outcome{}, err
	}
	ahead, err := r.deps.Git.Ahead(ctx, j.Worktree, j.Base)
	if err != nil {
		return machine.Outcome{}, err
	}
	if ahead == 0 {
		return failed(job.StageFinalize, fmt.Sprintf("short build made no commits ahead of %s", j.Base)), nil
	}
	requirements, err := readFile(r.out(handoff.Requirements, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	build, err := readFile(r.out(handoff.Build, ""))
	if err != nil {
		return machine.Outcome{}, err
	}
	sha, err := pushProof(ctx, r.deps.Exec, r.repo, r.paths.ProofDir, j.ID, filepath.Join(r.paths.RunDir, "proof.index"))
	if err != nil {
		return machine.Outcome{}, err
	}
	var proof []string
	if sha != "" {
		proof, err = proofFiles(r.paths.ProofDir)
		if err != nil {
			return machine.Outcome{}, err
		}
		sort.Strings(proof)
	}
	parts := []string{ui.RenderStatus(j, r.cfg, r.existingDocs()), "## Implementation evidence\n\n" + strings.TrimSpace(build)}
	if sha != "" {
		nwo, err := r.deps.GH.NameWithOwner(ctx)
		if err != nil {
			return machine.Outcome{}, err
		}
		parts = append(parts, proofSection(nwo, sha, proof))
	}
	body := strings.Join(parts, "\n\n") + "\n"
	bodyFile := filepath.Join(r.paths.JobDir, "pr-body.md")
	if err := os.WriteFile(bodyFile, []byte(body), 0o600); err != nil {
		return machine.Outcome{}, err
	}
	j = r.snapshot()
	pr := j.PR
	if pr == "" {
		pr, err = r.deps.GH.FindPR(ctx, j.Branch)
		if err != nil {
			return machine.Outcome{}, err
		}
	}
	title := r.prTitle(j, handoff.ParseRequirements(requirements).Title)
	if pr == "" {
		pr, err = r.deps.GH.CreateReadyPR(ctx, git.DraftPR{Branch: j.Branch, Base: j.Base, Title: title, BodyFile: bodyFile})
		if err != nil {
			return machine.Outcome{}, err
		}
		r.note("opened ready PR " + pr)
	} else {
		if err := r.deps.GH.EditTitle(ctx, pr, title); err != nil {
			return machine.Outcome{}, err
		}
		if err := r.deps.GH.EditBody(ctx, pr, bodyFile); err != nil {
			return machine.Outcome{}, err
		}
		isDraft, err := r.deps.GH.IsDraft(ctx, pr)
		if err != nil {
			return machine.Outcome{}, err
		}
		if isDraft {
			if err := r.deps.GH.Ready(ctx, pr); err != nil {
				return machine.Outcome{}, err
			}
		}
	}
	if err := r.update(func(j *job.Job) { j.PR = pr }); err != nil {
		return machine.Outcome{}, err
	}
	r.note("PR ready for review: " + pr)
	return done(job.StageFinalize), nil
}

func proofFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			files = append(files, entry.Name())
		}
	}
	return files, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
