package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/handoff"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/ui"
)

// Ticket kinds: what a waiting job needs, which sets its actions.
const (
	kindGrill      = "grill"
	kindReview     = "review"
	kindEnv        = "env"
	kindEscalation = "escalation"
	kindFailure    = "failure"
)

// The actions a ticket or the drawer offers.
const (
	actApprove  = "approve"
	actFeedback = "feedback"
	actRetry    = "retry"
	actDiscard  = "discard"
	actPR       = "pr"
	actWhy      = "why"
	actLogs     = "logs"
)

var (
	columnNames = append(slices.Clone(ui.Groups), "Done")
	emptyColumn = map[string]string{
		"Discovery":  "Nothing being explored",
		"Building":   "Nothing being built",
		"Validation": "Nothing in validation",
		"Deploy":     "Nothing being shipped",
		"Done":       "Nothing finished yet",
	}
)

// jobView is a job as the templates show it.
type jobView struct {
	ID      string
	Feature string
	Stage   string
	Branch  string
	// Step is the current step, `review (3/5)`; Group its column.
	Step, Group string
	Ago         string
	Badges      []string
	PR, QAURL   string
	PRNumber    string
	Running     []string
	// Note is the one line a finished job shows.
	Note      string
	Final     bool
	Discarded bool

	// Waiting jobs only.
	Needs    bool
	Kind     string
	Actions  []string
	Waited   string
	WaitedAt string
	// Title is what the human needs to do, or the judge's first question.
	Title, See    string
	More          int
	Detail        string
	Hint          []hintPart
	WhyTab, WhyAt string

	// Chips are the verdicts of the current phase; nil on finished jobs.
	Chips *chipRow
}

// chipRow is a row of verdict chips: the review lenses or the validators.
type chipRow struct {
	Label string
	Chips []chip
}

// chip is one verdict. Judge marks the judge's own.
type chip struct {
	Name, Text, Verdict, Mark string
	// Class is the daisyUI badge classes, written out in full for Tailwind.
	Class string
}

var (
	shortNames  = map[string]string{"product": "prod", "security": "sec", "capacity": "cap"}
	verdictMark = map[string]string{
		"PASS": "✓", "APPROVE": "✓", "CHANGES": "✗", "FAIL": "✗",
		"ENV": "!", "ESCALATE": "!", pendingVerdict: "…",
	}
)

const pendingVerdict = "pending"

// badgeClass is the badge of a verdict tone.
var badgeClass = map[string]string{
	"success": "badge badge-sm badge-soft badge-success",
	"warning": "badge badge-sm badge-soft badge-warning",
	"error":   "badge badge-sm badge-soft badge-error",
}

func newChip(name, verdict string, judge bool) chip {
	mark, ok := verdictMark[verdict]
	if !ok {
		mark = "?"
	}
	text := name
	if short, ok := shortNames[name]; ok {
		text = short
	}
	class, ok := badgeClass[tones[verdict]]
	switch {
	case verdict == pendingVerdict:
		class = "badge badge-sm badge-dash"
	case !ok:
		class = "badge badge-sm badge-soft badge-ghost"
	}
	if judge {
		class += " font-bold"
	}
	return chip{Name: name, Text: text, Verdict: verdict, Mark: mark, Class: class}
}

// chipsOf is the verdict chips of the current trip's latest phase: the
// validators and the validation judge once validation has started, else the
// lenses and the build judge. The judge reads pending while its stage runs.
func chipsOf(j job.Job) *chipRow {
	if len(j.Trips) == 0 {
		return nil
	}
	t := j.Trips[len(j.Trips)-1]
	row := func(label string, verdicts map[string]string, want []string, judge string, judgeStage job.Stage) *chipRow {
		if judge == "" && j.Stage == judgeStage {
			judge = pendingVerdict
		}
		if len(verdicts) == 0 && judge == "" {
			return nil
		}
		r := &chipRow{Label: label}
		for _, n := range order(slices.Collect(maps.Keys(verdicts)), want) {
			r.Chips = append(r.Chips, newChip(n, verdicts[n], false))
		}
		if judge != "" {
			r.Chips = append(r.Chips, newChip("judge", judge, true))
		}
		return r
	}
	if r := row("validation", t.Validations, config.KnownValidators, t.ValidationJudge, job.StageValidationJudge); r != nil {
		return r
	}
	return row("review", t.Reviews, handoff.Lenses, t.BuildJudge, job.StageBuildJudge)
}

// hintPart is a piece of the next-step hint: a command or the words between.
type hintPart struct {
	Code bool
	Text string
}

func (v jobView) Has(action string) bool { return slices.Contains(v.Actions, action) }

type column struct {
	Name  string
	Jobs  []jobView
	Empty string
	// Discarded are the discarded jobs of the Done column.
	Discarded []jobView
}

// boardView is the /board fragment.
type boardView struct {
	Project       string
	Needs         []jobView
	Columns       []column
	Running, Done int
	ShowDiscarded bool
	Empty         bool
	// OOB asks htmx to swap the header counts and the title along. It and
	// Sig stay out of the hash, so a full render and a poll agree.
	OOB bool   `json:"-"`
	Sig string `json:"-"`
}

// sigOf is a short hash of v, the data a fragment shows. A poll that sends
// it back and gets the same answer is told 204.
func sigOf(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // plain data: a programming error
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:6])
}

func (b boardView) NeedsCount() int { return len(b.Needs) }

func (s *Server) buildBoard(showDiscarded bool) boardView {
	jobs := job.List(s.repo)
	b := boardView{Project: s.project, ShowDiscarded: showDiscarded, Empty: len(jobs) == 0}
	for _, n := range columnNames {
		b.Columns = append(b.Columns, column{Name: n, Empty: emptyColumn[n]})
	}
	var waiting []job.Job
	for _, j := range jobs {
		switch {
		case ui.NeedsYou(j):
			waiting = append(waiting, j)
		case j.Stage == job.StageDiscarded:
			c := &b.Columns[len(b.Columns)-1]
			c.Discarded = append(c.Discarded, s.cardView(j))
		case j.Stage == job.StageDone:
			c := &b.Columns[len(b.Columns)-1]
			c.Jobs = append(c.Jobs, s.cardView(j))
			b.Done++
		default:
			i := slices.Index(columnNames, ui.GroupOf(j))
			if i < 0 {
				i = 0
			}
			b.Columns[i].Jobs = append(b.Columns[i].Jobs, s.cardView(j))
			b.Running++
		}
	}
	// The longest wait first.
	slices.SortStableFunc(waiting, func(a, c job.Job) int { return waitedSince(a).Compare(waitedSince(c)) })
	for _, j := range waiting {
		b.Needs = append(b.Needs, s.cardView(j))
	}
	b.Sig = sigOf(b)
	return b
}

func waitedSince(j job.Job) time.Time {
	if j.WaitingSince != nil {
		return *j.WaitingSince
	}
	return j.UpdatedAt
}

// cardView is j for the board: view, plus the ages, which move with the
// clock. The drawer shows none, so its sig never depends on the time.
func (s *Server) cardView(j job.Job) jobView {
	v := s.view(j)
	now := s.deps.Now()
	v.Ago = ui.Ago(j.UpdatedAt, now)
	if v.Needs {
		v.Waited = ui.Ago(waitedSince(j), now)
		v.WaitedAt = waitedSince(j).Local().Format("2006-01-02 15:04:05")
	}
	return v
}

// view is j for the templates, without the ages.
func (s *Server) view(j job.Job) jobView {
	v := jobView{
		ID: j.ID, Feature: j.Feature, Stage: string(j.Stage), Branch: j.Branch,
		Step: ui.StepLabel(j), Group: ui.GroupOf(j),
		PR: safeURL(j.PR), QAURL: safeURL(j.QAURL), PRNumber: ui.PRNumber(j.PR),
		Running: j.Running,
	}
	if j.Cycle > 1 {
		v.Badges = append(v.Badges, fmt.Sprintf("cycle %d", j.Cycle))
	}
	if j.Trip > 0 {
		cfg, _ := config.Load(s.repo)
		v.Badges = append(v.Badges, fmt.Sprintf("trip %d/%d", j.Trip, cfg.MaxTrips+j.ExtraTrips))
	}
	switch j.Stage {
	case job.StageDone:
		v.Final = true
		switch {
		case j.Deliverable == job.DeliverReport:
			v.Note = "Report delivered"
		case j.Ready != nil && !*j.Ready:
			v.Note = "PR left as a draft"
		default:
			v.Note = "PR ready for review"
		}
	case job.StageDiscarded:
		v.Final, v.Discarded, v.Note = true, true, "Discarded"
	}
	if !v.Final {
		v.Chips = chipsOf(j)
	}
	if ui.NeedsYou(j) {
		s.ticket(&v, j)
	}
	return v
}

var seeSuffix = regexp.MustCompile(`; see .*$`)

// ticket fills what only a waiting job has.
func (s *Server) ticket(v *jobView, j job.Job) {
	v.Needs = true
	what := ui.WhatFor(j)
	v.Title = what
	if loc := seeSuffix.FindStringIndex(what); loc != nil {
		v.Title, v.See = what[:loc[0]], what[loc[0]+2:]
	}
	v.Hint = hintParts(ui.NextHint(j))
	withPR := func(a ...string) []string {
		if v.PR == "" {
			return slices.DeleteFunc(a, func(x string) bool { return x == actPR })
		}
		return a
	}
	switch {
	case j.Stage == job.StageRequirements:
		v.Kind, v.Actions = kindGrill, []string{actDiscard}
	case j.Stage == job.StageHumanReview:
		v.Kind = kindReview
		if j.Deliverable == job.DeliverReport {
			v.Actions = []string{actApprove, actFeedback, actDiscard}
		} else {
			v.Actions = withPR(actApprove, actFeedback, actPR, actDiscard)
		}
	case j.CapHit == job.CapEnv:
		v.Kind, v.Actions = kindEnv, []string{actRetry, actApprove, actWhy, actDiscard}
	case j.WaitingFor == job.WaitEscalation:
		v.Kind = kindEscalation
		v.Actions = withPR(actApprove, actFeedback, actWhy, actPR, actDiscard)
		if q, more := s.firstQuestion(j); q != "" {
			v.Title, v.See, v.More = "Decide: "+q, "", more
		}
	default:
		v.Kind, v.Actions = kindFailure, []string{actRetry, actLogs, actDiscard}
		_, tail, _ := strings.Cut(j.Reason, "\n")
		v.Detail = strings.TrimSpace(tail)
	}
	if v.Has(actWhy) {
		file := j.QuestionsFile
		if file == "" {
			file = j.ReasonFile
		}
		if rel, ok := s.jobRel(j.ID, file); ok {
			v.WhyAt, v.WhyTab = rel, "trips"
			if strings.HasPrefix(rel, "docs/") {
				v.WhyTab = "docs"
			}
		} else {
			v.Actions = slices.DeleteFunc(slices.Clone(v.Actions), func(x string) bool { return x == actWhy })
		}
	}
}

// jobRel is file relative to the job's folder; false when it is empty or
// outside it.
func (s *Server) jobRel(id, file string) (string, bool) {
	if file == "" {
		return "", false
	}
	rel, err := filepath.Rel(job.NewPaths(s.repo, id).JobDir, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

var (
	questionsHeading = regexp.MustCompile(`(?i)^#{1,6}\s*questions\b`)
	questionItem     = regexp.MustCompile(`^\s*([-*+]|\d+[.)])\s+`)
)

// firstQuestion is the first item under `## Questions` of the judge's file,
// and how many more there are.
func (s *Server) firstQuestion(j job.Job) (string, int) {
	rel, ok := s.jobRel(j.ID, j.QuestionsFile)
	if !ok {
		return "", 0
	}
	root, err := os.OpenRoot(job.NewPaths(s.repo, j.ID).JobDir)
	if err != nil {
		return "", 0
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(rel)
	if err != nil {
		return "", 0
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n")
	at := slices.IndexFunc(lines, questionsHeading.MatchString)
	if at < 0 {
		return "", 0
	}
	var body []string
	for _, l := range lines[at+1:] {
		if strings.HasPrefix(l, "#") {
			break
		}
		if strings.TrimSpace(l) != "" {
			body = append(body, l)
		}
	}
	var items []string
	for _, l := range body {
		if questionItem.MatchString(l) {
			items = append(items, questionItem.ReplaceAllString(l, ""))
		}
	}
	if len(items) == 0 && len(body) > 0 {
		items = body[:1]
	}
	if len(items) == 0 || strings.HasPrefix(strings.ToLower(strings.TrimSpace(items[0])), "none") {
		return "", 0
	}
	return strings.TrimSpace(items[0]), len(items) - 1
}

// hintParts splits `a   or   b   (see f)` into commands and the words
// between, for the page to put in <code>.
func hintParts(hint string) []hintPart {
	if hint == "" {
		return nil
	}
	body, see, hasSee := strings.Cut(hint, "   (see ")
	var out []hintPart
	for i, alt := range strings.Split(body, "   or   ") {
		if i > 0 {
			out = append(out, hintPart{Text: " or "})
		}
		out = append(out, hintPart{Code: true, Text: alt})
	}
	if hasSee {
		out = append(out, hintPart{Text: " (see " + see})
	}
	return out
}

// safeURL is u when it is an absolute http(s) URL, else "". For links that
// leave the page.
func safeURL(u string) string {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" || strings.ContainsAny(u, " \t\r\n") {
		return ""
	}
	return u
}

// actions is a job's buttons. Prefix keeps element ids apart where a job is
// shown twice, as a ticket and in the drawer.
type actions struct {
	Job    jobView
	Prefix string
}

var funcs = template.FuncMap{
	"queryEscape": url.QueryEscape,
	"pathEscape":  url.PathEscape,
	"actions":     func(j jobView, prefix string) actions { return actions{j, prefix} },
}
