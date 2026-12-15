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
	discardedLane = "Discarded"
	needsLane     = "Needs you"
	doneLane      = "Done"
)

var (
	// laneNames are the board's lanes, in order: the discarded jobs, left of
	// the human's; then the pipeline's groups and the finished jobs.
	laneNames = slices.Concat([]string{discardedLane, needsLane}, ui.Groups, []string{doneLane})
	emptyLane = map[string]string{
		discardedLane: "Nothing discarded",
		needsLane:     "Nothing needs you. The factory is on it.",
		"Discovery":   "Nothing being explored",
		"Building":    "Nothing being built",
		"Validation":  "Nothing in validation",
		"Deploy":      "Nothing being shipped",
		doneLane:      "Nothing finished yet",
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
	// Tab is the card's tab beside its id: the step, or what a ticket needs.
	Tab string
	// Ago is the time since the last update, Started since the job began.
	Ago, Started string
	Badges       []string
	PR, QAURL    string
	PRNumber     string
	Running      []string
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

// lane is a column of the board. A shut lane is a pill with its count and
// name; its cards stay in the page, hidden, so a click opens it at once.
type lane struct {
	Key, Name, Empty string
	Count            int
	// Fill is how far down the pill its color runs: its cards, up to maxFill.
	Fill int
	Shut bool
	// Fixed is the needs lane, in the middle: always open, no toggle, the
	// new-job card on top.
	Fixed bool
	// Left is the discarded lane, which sits left of needs.
	Left bool
	Jobs []jobView
}

// maxFill is the most cards a pill's color grows for; app.css has a step for
// each fill up to it.
const maxFill = 20

func fillOf(cards int) int { return min(cards, maxFill) }

// laneKey is the lane's id in the page and the lane cookie: its first word,
// lowercase.
func laneKey(name string) string { return strings.ToLower(strings.Fields(name)[0]) }

// openLane is the one lane the reader opened besides needs, from the lane
// cookie; "" when none is.
func openLane(r *http.Request) string {
	c, err := r.Cookie("lane")
	if err != nil {
		return ""
	}
	return c.Value
}

// boardView is the /board fragment.
type boardView struct {
	Project              string
	Lanes                []lane
	Starts               []startView
	Needs, Running, Done int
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

// stepCard is a running job's card with its step's place, for ordering.
type stepCard struct {
	view jobView
	rank int
}

// buildBoard is the board with the open lane, as openLane reads it, open.
func (s *Server) buildBoard(open string) boardView {
	jobs := job.List(s.repo)
	b := boardView{Project: s.project, Empty: len(jobs) == 0}
	var waiting []job.Job
	var done, discarded []jobView
	running := map[string][]stepCard{}
	ids := map[string]bool{}
	for _, j := range jobs {
		ids[j.ID] = true
		switch {
		case ui.NeedsYou(j):
			waiting = append(waiting, j)
		case j.Stage == job.StageDiscarded:
			discarded = append(discarded, s.laneCard(j))
		case j.Stage == job.StageDone:
			done = append(done, s.laneCard(j))
		default:
			c := stepCard{view: s.laneCard(j), rank: ui.Rank(j.Stage)}
			if st, ok := ui.CurrentStep(j); ok {
				c.rank = ui.Rank(st.Stage)
			}
			group := ui.GroupOf(j)
			if !slices.Contains(ui.Groups, group) {
				group = ui.Groups[0]
			}
			running[group] = append(running[group], c)
		}
	}
	// Discard moves a job's folder to the archive, so List no longer sees it.
	for _, a := range job.ListArchived(s.repo) {
		v := s.cardView(a.Job)
		v.Stamp = lastMove(a.ActivityLog)
		discarded = append(discarded, v)
	}
	// The longest wait first.
	slices.SortStableFunc(waiting, func(a, c job.Job) int { return waitedSince(a).Compare(waitedSince(c)) })
	for _, name := range laneNames {
		l := lane{Key: laneKey(name), Name: name, Empty: emptyLane[name]}
		switch name {
		case needsLane:
			for _, j := range waiting {
				l.Jobs = append(l.Jobs, s.cardView(j))
			}
		case discardedLane:
			l.Jobs, l.Left = discarded, true
		case doneLane:
			l.Jobs = done
		default:
			l.Jobs = byStep(running[name])
		}
		l.Count = len(l.Jobs)
		l.Fill = fillOf(l.Count)
		// What needs you never hides; of the others, one at a time is open.
		l.Fixed = name == needsLane
		l.Shut = !l.Fixed && l.Key != open
		b.Lanes = append(b.Lanes, l)
	}
	b.Starts = s.startsView(ids)
	b.Needs, b.Running, b.Done = len(waiting), len(jobs)-len(waiting)-len(done)-len(discarded), len(done)
	b.Sig = sigOf(b)
	return b
}

// start is a `factory new` the page started, with its output in Log.
type start struct {
	ID           int
	Feature, Log string
}

// startView is a start as the needs lane shows it: the last line of its log,
// or why it failed.
type startView struct {
	ID                             int
	Feature, Progress, Failed, Log string
}

var (
	ansiCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// madeJob is the line `factory new` logs once it has the job's id.
	madeJob = regexp.MustCompile(`^✓ job (\S+) on `)
)

// startsView is the starts still to show. A start whose job is among ids is
// done: it is forgotten, and the job's own ticket shows instead.
func (s *Server) startsView(ids map[string]bool) []startView {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []startView
	kept := s.starts[:0]
	for _, st := range s.starts {
		v := startView{ID: st.ID, Feature: st.Feature, Log: st.Log}
		if rel, err := filepath.Rel(s.repo, st.Log); err == nil {
			v.Log = rel
		}
		data, _ := os.ReadFile(st.Log) // not there yet: nothing logged
		made := false
		for _, l := range strings.Split(ansiCode.ReplaceAllString(string(data), ""), "\n") {
			if l = strings.TrimSpace(l); l == "" {
				continue
			}
			if m := madeJob.FindStringSubmatch(l); m != nil && ids[m[1]] {
				made = true
			}
			if why, ok := strings.CutPrefix(l, "factory: "); ok {
				v.Failed = why
			}
			v.Progress = l
		}
		if made {
			continue
		}
		kept = append(kept, st)
		out = append(out, v)
	}
	s.starts = kept
	return out
}

// byStep is a lane's cards in pipeline order, the furthest along last.
func byStep(cards []stepCard) []jobView {
	slices.SortStableFunc(cards, func(a, b stepCard) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]jobView, len(cards))
	for i, c := range cards {
		out[i] = c.view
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
	v.Ago, v.Started = ui.Ago(j.UpdatedAt, now), ui.Ago(j.CreatedAt, now)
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
		Running: j.Running, Tab: ui.StageLabel(j.Stage),
	}
	if st, ok := ui.CurrentStep(j); ok {
		v.Tab = st.Label
	}
	if j.Small() {
		v.Badges = append(v.Badges, "small")
	}
	if l := j.RexLabel(); l != "" {
		v.Badges = append(v.Badges, "rex "+l)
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
		// No note: the tab and the stamp say it.
		v.Final, v.Discarded = true, true
	}
	if !v.Final {
		v.Chips = chipsOf(j)
	}
	if ui.NeedsYou(j) {
		s.ticket(&v, j)
	}
	return v
}

var (
	seeSuffix = regexp.MustCompile(`; see .*$`)
	// kindTabs are a ticket's tab: what it needs from you.
	kindTabs = map[string]string{
		kindGrill: "questions", kindReview: "your review", kindEnv: "QA env",
		kindEscalation: "decide", kindFailure: "failed",
	}
)

// ticket fills what only a waiting job has.
func (s *Server) ticket(v *jobView, j job.Job) {
	v.Needs = true
	// The card links the PR: its title needs no URL.
	what := strings.TrimSuffix(ui.WhatFor(j), ": "+j.PR)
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
	v.Tab = kindTabs[v.Kind]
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

// laneArgs is a lane and the board it is on, for the lane template.
type laneArgs struct {
	Lane  lane
	Board boardView
}

var funcs = template.FuncMap{
	"queryEscape": url.QueryEscape,
	"pathEscape":  url.PathEscape,
	"actions":     func(j jobView, prefix string) actions { return actions{j, prefix} },
	"withBoard":   func(l lane, b boardView) laneArgs { return laneArgs{l, b} },
}
