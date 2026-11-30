package dashboard

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net/http"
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
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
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

const (
	needsLane = "Needs you"
	doneLane  = "Done"
)

var (
	// laneNames are the board's lanes, in order: the human's, the pipeline's
	// groups, then the finished jobs.
	laneNames = slices.Concat([]string{needsLane}, ui.Groups, []string{doneLane})
	emptyLane = map[string]string{
		needsLane:    "Nothing needs you. The factory is on it.",
		"Discovery":  "Nothing being explored",
		"Building":   "Nothing being built",
		"Validation": "Nothing in validation",
		"Deploy":     "Nothing being shipped",
		doneLane:     "Nothing finished yet",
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
	// Stamp is a card's last move; nil on tickets.
	Stamp *stamp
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

// lane is a column of the board. A shut lane shows only its head; its cards
// stay in the page, hidden, so a click opens it at once.
type lane struct {
	Key, Name, Empty string
	Count            int
	Shut             bool
	Sections         []section
	// Discarded are the discarded jobs of the Done lane.
	Discarded []jobView
}

// section is a lane's jobs at one step. Label is "" in a lane without
// steps: the needs and done lanes.
type section struct {
	Label string
	Jobs  []jobView
}

// laneKey is the lane's id in the page and the lanes cookie: its first word,
// lowercase.
func laneKey(name string) string { return strings.ToLower(strings.Fields(name)[0]) }

// laneMarks are the lanes the reader opened (true) or shut (false) by hand,
// from the lanes cookie: `+deploy.-building`. A lane with no mark is shut
// when it is empty.
func laneMarks(r *http.Request) map[string]bool {
	marks := map[string]bool{}
	c, err := r.Cookie("lanes")
	if err != nil {
		return marks
	}
	for _, m := range strings.Split(c.Value, ".") {
		if len(m) > 1 && (m[0] == '+' || m[0] == '-') {
			marks[m[1:]] = m[0] == '+'
		}
	}
	return marks
}

// boardView is the /board fragment.
type boardView struct {
	Project              string
	Lanes                []lane
	Needs, Running, Done int
	ShowDiscarded        bool
	Empty                bool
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

// stepCard is a running job's card with its step, for its lane's sections.
type stepCard struct {
	view  jobView
	label string
	rank  int
}

func (s *Server) buildBoard(showDiscarded bool, marks map[string]bool) boardView {
	jobs := job.List(s.repo)
	b := boardView{Project: s.project, ShowDiscarded: showDiscarded, Empty: len(jobs) == 0}
	var waiting []job.Job
	var done, discarded []jobView
	running := map[string][]stepCard{}
	for _, j := range jobs {
		switch {
		case ui.NeedsYou(j):
			waiting = append(waiting, j)
		case j.Stage == job.StageDiscarded:
			discarded = append(discarded, s.laneCard(j))
		case j.Stage == job.StageDone:
			done = append(done, s.laneCard(j))
		default:
			c := stepCard{view: s.laneCard(j), label: string(j.Stage), rank: ui.Rank(j.Stage)}
			if st, ok := ui.CurrentStep(j); ok {
				c.label, c.rank = st.Label, ui.Rank(st.Stage)
			}
			group := ui.GroupOf(j)
			if !slices.Contains(ui.Groups, group) {
				group = ui.Groups[0]
			}
			running[group] = append(running[group], c)
		}
	}
	// The longest wait first.
	slices.SortStableFunc(waiting, func(a, c job.Job) int { return waitedSince(a).Compare(waitedSince(c)) })
	for _, name := range laneNames {
		l := lane{Key: laneKey(name), Name: name, Empty: emptyLane[name]}
		switch name {
		case needsLane:
			var tickets []jobView
			for _, j := range waiting {
				tickets = append(tickets, s.cardView(j))
			}
			l.Sections = flat(tickets)
		case doneLane:
			l.Sections, l.Discarded = flat(done), discarded
		default:
			l.Sections = sections(running[name])
		}
		for _, sec := range l.Sections {
			l.Count += len(sec.Jobs)
		}
		if open, marked := marks[l.Key]; marked {
			l.Shut = !open
		} else {
			l.Shut = l.Count == 0
		}
		b.Lanes = append(b.Lanes, l)
	}
	b.Needs, b.Running, b.Done = len(waiting), len(jobs)-len(waiting)-len(done)-len(discarded), len(done)
	b.Sig = sigOf(b)
	return b
}

// flat is one unlabeled section of jobs; none when there are no jobs.
func flat(jobs []jobView) []section {
	if len(jobs) == 0 {
		return nil
	}
	return []section{{Jobs: jobs}}
}

// sections groups a lane's cards by step, in pipeline order.
func sections(cards []stepCard) []section {
	slices.SortStableFunc(cards, func(a, b stepCard) int { return cmp.Compare(a.rank, b.rank) })
	var out []section
	for i, c := range cards {
		if i == 0 || c.rank != cards[i-1].rank {
			out = append(out, section{Label: c.label})
		}
		last := &out[len(out)-1]
		last.Jobs = append(last.Jobs, c.view)
	}
	return out
}

// laneCard is j as a card, with the stamp of its last move.
func (s *Server) laneCard(j job.Job) jobView {
	v := s.cardView(j)
	v.Stamp = lastMove(job.NewPaths(s.repo, j.ID).ActivityLog)
	return v
}

// stamp is a card's last move: whether you made it, what it was, and its
// time of day, `15:04:05`.
type stamp struct {
	You      bool
	Text, At string
}

// Short is the stamp's time without the seconds.
func (s stamp) Short() string { return s.At[:5] }

const stampTail = 4 << 10

var (
	// moveLine is a stage line of activity.log: `15:04:05 [<command>: ]<from> → <to>[ (<detail>)]`.
	moveLine  = regexp.MustCompile(`^(\d\d:\d\d:\d\d) (?:([a-z]+): )?([a-z-]+) → ([a-z-]+)(?: \((.*)\))?$`)
	yourMoves = map[machine.CommandKind]string{
		machine.CmdApprove:  "you approved",
		machine.CmdFeedback: "you sent feedback",
		machine.CmdRetry:    "you retried",
		machine.CmdUnblock:  "you unblocked",
		machine.CmdDiscard:  "you discarded",
	}
)

// lastMove is the stamp of the last stage line in the tail of the activity
// log; nil when there is none.
func lastMove(file string) *stamp {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	off := max(0, info.Size()-stampTail)
	buf := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	for _, l := range slices.Backward(strings.Split(string(buf), "\n")) {
		m := moveLine.FindStringSubmatch(l)
		switch {
		case m == nil:
			continue
		case m[2] != "":
			if text, ok := yourMoves[machine.CommandKind(m[2])]; ok {
				return &stamp{You: true, Text: text, At: m[1]}
			}
			continue
		}
		text := ui.StageLabel(job.Stage(m[3])) + " → " + ui.StageLabel(job.Stage(m[4]))
		if m[5] != "" {
			text += " · " + m[5]
		}
		return &stamp{Text: text, At: m[1]}
	}
	return nil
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
