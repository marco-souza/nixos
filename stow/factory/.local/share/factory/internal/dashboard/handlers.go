package dashboard

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/app"
	"github.com/marco-souza/nixos/stow/factory/internal/config"
	"github.com/marco-souza/nixos/stow/factory/internal/handoff"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
)

const (
	activityLines = 200
	maxLogLines   = 2000
	logWidth      = 160
	maxFileBytes  = 8 << 20
)

// The tabs of the drawer, in order.
var tabs = []string{"timeline", "docs", "trips", "logs"}

// render writes the template, or a 500 when it fails.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// fail answers with the message as the body, which the page shows as a toast.
func fail(w http.ResponseWriter, err error) {
	var ce *machine.CommandError
	var le *job.LockError
	switch {
	case errors.As(err, &ce):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.As(err, &le):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	s.render(w, "page", s.buildBoard(openLane(r)))
}

func (s *Server) boardHandler(w http.ResponseWriter, r *http.Request) {
	b := s.buildBoard(openLane(r))
	if sig := r.URL.Query().Get("sig"); sig != "" && sig == b.Sig {
		w.WriteHeader(http.StatusNoContent) // htmx swaps nothing: focus and scroll stay
		return
	}
	b.OOB = true
	s.render(w, "board", b)
}

// lookup is the job of the request, or a 404 already written.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (job.Job, bool) {
	j, err := app.Find(s.repo, r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return job.Job{}, false
	}
	return j, true
}

type activityLine struct{ Time, Text, Class string }

type docItem struct {
	Name, Path string
	Exists     bool
}

type tripFile struct {
	Label, Path, Verdict, Tone string
}

type tripGroup struct {
	Title string
	Files []tripFile
}

type logItem struct {
	Name    string
	Running bool
}

// pane is the right-hand view of the docs, trips and logs tabs.
type pane struct {
	ID, Path string
	Body     template.HTML
	Lines    []logLine
	Missing  string
	Poll     string
}

// logLine is one formatted log line: a tool call (`▸ Name args`), an error,
// a success or text.
type logLine struct{ Class, Tool, Text string }

func logLines(lines []string) []logLine {
	out := make([]logLine, len(lines))
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "▸ "):
			tool, rest, _ := strings.Cut(strings.TrimPrefix(l, "▸ "), " ")
			out[i] = logLine{Class: "tool", Tool: tool, Text: strings.TrimSpace(rest)}
		case strings.HasPrefix(l, "✗"):
			out[i] = logLine{Class: "err", Text: l}
		case strings.HasPrefix(l, "✓"):
			out[i] = logLine{Class: "ok", Text: l}
		default:
			out[i] = logLine{Class: "text", Text: l}
		}
	}
	return out
}

type drawerView struct {
	Job      jobView
	Tab      string
	Tabs     []string
	Activity []activityLine
	Docs     []docItem
	Trips    []tripGroup
	Logs     []logItem
	Current  string
	Pane     pane `json:"-"`
	// OOB marks a poll's answer, which brings #drawer-head back with the new
	// Sig. It and Sig stay out of the hash.
	OOB bool   `json:"-"`
	Sig string `json:"-"`
}

var failLine = regexp.MustCompile(`failed|timed out|exited with code|was not written|✗`)

func (s *Server) drawer(w http.ResponseWriter, r *http.Request) {
	j, ok := s.lookup(w, r)
	if !ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `<div id="drawer-root" class="p-6">Job not found</div>`)
		return
	}
	paths := job.NewPaths(s.repo, j.ID)
	tab := r.URL.Query().Get("tab")
	if !slices.Contains(tabs, tab) {
		tab = "timeline"
	}
	d := drawerView{Job: s.view(j), Tab: tab, Tabs: tabs, Current: r.URL.Query().Get("pick")}
	var fill func()
	switch tab {
	case "timeline":
		d.Activity = activity(paths.ActivityLog)
	case "docs":
		fill = s.docsTab(&d, j, paths)
	case "trips":
		fill = s.tripsTab(&d, j, paths)
	case "logs":
		fill = s.logsTab(&d, j)
	}
	d.Sig = sigOf(d)
	// A poll carries the last sig: it gets the header and the list, or 204.
	if sig, poll := r.URL.Query()["sig"]; poll {
		if len(sig) > 0 && sig[0] == d.Sig {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		d.OOB = true
		s.render(w, "drawer-poll", d)
		return
	}
	if fill != nil {
		fill()
	}
	s.render(w, "drawer", d)
}

// activity is the last lines of the activity log, newest first.
func activity(file string) []activityLine {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	lines = lines[max(0, len(lines)-activityLines):]
	out := make([]activityLine, 0, len(lines))
	for _, l := range slices.Backward(lines) {
		a := activityLine{Text: l}
		if len(l) > 9 && l[2] == ':' && l[5] == ':' && l[8] == ' ' {
			a.Time, a.Text = l[:8], l[9:]
		}
		switch {
		case strings.Contains(a.Text, " → "):
			a.Class = "stage"
		case failLine.MatchString(a.Text):
			a.Class = "fail"
		}
		out = append(out, a)
	}
	return out
}

// docsTab lists the docs and returns what fills the pane.
func (s *Server) docsTab(d *drawerView, j job.Job, p job.Paths) func() {
	var written []string
	for _, k := range job.DocKinds {
		rel := "docs/" + k + ".md"
		_, err := os.Stat(filepath.Join(p.JobDir, filepath.FromSlash(rel)))
		d.Docs = append(d.Docs, docItem{Name: strings.ReplaceAll(k, "-", " "), Path: rel, Exists: err == nil})
		if err == nil {
			written = append(written, rel)
		}
	}
	if d.Current == "" && len(written) > 0 {
		d.Current = written[len(written)-1]
	}
	found := len(written) > 0 || d.Current != ""
	return func() { s.openPane(d, j, "No docs yet.", found) }
}

var tripFileRe = regexp.MustCompile(`^(review|validation)-(.+)\.md$`)

// order sorts names by their place in want; the unknown go last.
func order(names []string, want []string) []string {
	slices.Sort(names)
	slices.SortStableFunc(names, func(a, b string) int {
		ia, ib := slices.Index(want, a), slices.Index(want, b)
		if ia < 0 {
			ia = len(want)
		}
		if ib < 0 {
			ib = len(want)
		}
		return ia - ib
	})
	return names
}

var tones = map[string]string{
	"PASS": "success", "APPROVE": "success",
	"CHANGES": "warning", "ENV": "warning",
	"FAIL": "error", "ESCALATE": "error",
}

// tripsTab lists the trips and returns what fills the pane.
func (s *Server) tripsTab(d *drawerView, j job.Job, p job.Paths) func() {
	var all []string
	var firstJudge string
	n := len(j.Trips)
	entries, _ := os.ReadDir(p.JobDir)
	for _, e := range entries {
		var k int
		if e.IsDir() && strings.HasPrefix(e.Name(), "trip-") {
			if v, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "trip-")); err == nil {
				k = v
			}
		}
		n = max(n, k)
	}
	for k := n; k >= 1; k-- {
		dir := p.TripDir(k)
		files, _ := os.ReadDir(dir)
		has := map[string]bool{}
		for _, f := range files {
			if !f.IsDir() {
				has[f.Name()] = true
			}
		}
		var rec *job.TripRecord
		if k <= len(j.Trips) {
			rec = &j.Trips[k-1]
		}
		var g tripGroup
		g.Title = "trip-" + strconv.Itoa(k)
		if rec != nil {
			g.Title = "Trip " + strconv.Itoa(rec.Trip) + ", cycle " + strconv.Itoa(rec.Cycle)
		}
		used := map[string]bool{}
		add := func(label, verdict, name string) {
			used[name] = true
			f := tripFile{Label: label, Verdict: verdict, Tone: tones[verdict]}
			if has[name] {
				f.Path = "trip-" + strconv.Itoa(k) + "/" + name
			}
			g.Files = append(g.Files, f)
		}
		if rec != nil && len(rec.Built) > 0 {
			add("build", "built "+strings.Join(rec.Built, ", "), "build.md")
			g.Files[len(g.Files)-1].Tone = ""
		} else if has["build.md"] {
			add("build", "", "build.md")
		}
		var names []string
		if rec != nil {
			for l := range rec.Reviews {
				names = append(names, l)
			}
		}
		for f := range has {
			if m := tripFileRe.FindStringSubmatch(f); m != nil && m[1] == "review" {
				names = append(names, m[2])
			}
		}
		for _, l := range order(slices.Compact(slices.Sorted(slices.Values(names))), handoff.Lenses) {
			v := ""
			if rec != nil {
				v = rec.Reviews[l]
			}
			add(l+" review", v, "review-"+l+".md")
		}
		if (rec != nil && rec.BuildJudge != "") || has["build-judge.md"] {
			v := ""
			if rec != nil {
				v = rec.BuildJudge
			}
			add("build judge", v, "build-judge.md")
		}
		if has["rebase.md"] {
			add("rebase", "", "rebase.md")
		}
		names = nil
		if rec != nil {
			for v := range rec.Validations {
				names = append(names, v)
			}
		}
		for f := range has {
			if m := tripFileRe.FindStringSubmatch(f); m != nil && m[1] == "validation" && !strings.HasPrefix(m[2], "judge") && !strings.Contains(m[2], ".") {
				names = append(names, m[2])
			}
		}
		for _, v := range order(slices.Compact(slices.Sorted(slices.Values(names))), config.KnownValidators) {
			verdict := ""
			if rec != nil {
				verdict = rec.Validations[v]
			}
			add(v+" validator", verdict, "validation-"+v+".md")
		}
		if (rec != nil && rec.ValidationJudge != "") || has["validation-judge.md"] {
			v := ""
			if rec != nil {
				v = rec.ValidationJudge
			}
			add("validation judge", v, "validation-judge.md")
		}
		for _, f := range slices.Sorted(maps.Keys(has)) {
			if !used[f] {
				add(f, "", f)
			}
		}
		if len(g.Files) == 0 {
			continue
		}
		for _, f := range g.Files {
			if f.Path == "" {
				continue
			}
			all = append(all, f.Path)
			if firstJudge == "" && strings.HasSuffix(f.Label, "judge") {
				firstJudge = f.Path
			}
		}
		d.Trips = append(d.Trips, g)
	}
	extras := tripGroup{Title: "Discovery reviews"}
	for _, r := range slices.Backward(j.Discovery) {
		name := "discovery-review-" + strconv.Itoa(r.N) + ".md"
		if _, err := os.Stat(filepath.Join(p.JobDir, name)); err == nil {
			extras.Files = append(extras.Files, tripFile{Label: "review " + strconv.Itoa(r.N), Path: name, Verdict: r.Verdict, Tone: tones[r.Verdict]})
			all = append(all, name)
		}
	}
	if len(extras.Files) > 0 {
		d.Trips = append(d.Trips, extras)
	}
	fb := tripGroup{Title: "Your feedback"}
	for k := j.FeedbackCount; k >= 1; k-- {
		name := "feedback-" + strconv.Itoa(k) + ".md"
		if _, err := os.Stat(filepath.Join(p.JobDir, name)); err == nil {
			fb.Files = append(fb.Files, tripFile{Label: "feedback " + strconv.Itoa(k), Path: name})
			all = append(all, name)
		}
	}
	if len(fb.Files) > 0 {
		d.Trips = append(d.Trips, fb)
	}
	if d.Current == "" && len(all) > 0 {
		// By default the newest judge's file: it sums up the trip.
		d.Current = firstJudge
		if d.Current == "" {
			d.Current = all[0]
		}
	}
	found := len(all) > 0 || d.Current != ""
	return func() { s.openPane(d, j, "No trips yet.", found) }
}

// logsTab lists the logs and returns what fills the pane.
func (s *Server) logsTab(d *drawerView, j job.Job) func() {
	p := job.NewPaths(s.repo, j.ID)
	running := map[string]bool{}
	for _, w := range j.Running {
		running[w] = true
	}
	for _, name := range logNames(p.LogsDir) {
		d.Logs = append(d.Logs, logItem{Name: name, Running: running[windowOf(name)]})
	}
	if d.Current == "" && len(d.Logs) > 0 {
		d.Current = d.Logs[0].Name
	}
	return func() {
		if d.Current == "" {
			d.Pane = pane{ID: "view", Missing: "No agent logs yet."}
			return
		}
		d.Pane = s.logPane(j.ID, d.Current)
	}
}

var windowSuffix = regexp.MustCompile(`^(.*)-1$`)

// windowOf is the window a log's agent runs under: `reviewer-code-1` in
// `reviewer-code`, `reviewer-code-2` in `reviewer-code-2`.
func windowOf(log string) string {
	if m := windowSuffix.FindStringSubmatch(log); m != nil {
		return m[1]
	}
	return log
}

// logNames are the logs (`<role>-<n>`, no extension) of logsDir, newest first.
func logNames(logsDir string) []string {
	entries, _ := os.ReadDir(logsDir)
	type l struct {
		name string
		at   int64
	}
	var logs []l
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok || e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil {
			logs = append(logs, l{name, fi.ModTime().UnixNano()})
		}
	}
	slices.SortFunc(logs, func(a, b l) int {
		if a.at != b.at {
			return int(b.at - a.at)
		}
		return strings.Compare(b.name, a.name)
	})
	names := make([]string, len(logs))
	for i, x := range logs {
		names[i] = x.name
	}
	return names
}

func (s *Server) logPane(id, name string) pane {
	logs := job.NewPaths(s.repo, id).LogsDir
	// Only names the job lists: name never becomes a path of its own making.
	if !slices.Contains(logNames(logs), name) {
		return pane{ID: "view", Missing: "No log " + name}
	}
	root, err := os.OpenRoot(logs)
	if err != nil {
		return pane{ID: "view", Missing: "Couldn't read " + name}
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(name + ".log")
	if err != nil {
		return pane{ID: "view", Missing: "Couldn't read " + name}
	}
	lines := app.FormatLog(string(data), logWidth)
	lines = lines[max(0, len(lines)-maxLogLines):]
	return pane{ID: "view", Path: name, Lines: logLines(lines), Poll: "/jobs/" + id + "/log?name=" + url.QueryEscape(name) + "&lines=500"}
}

// openPane fills the view of a tab with the file d.Current names.
func (s *Server) openPane(d *drawerView, j job.Job, none string, found bool) {
	if !found || d.Current == "" {
		d.Pane = pane{ID: "view", Missing: none}
		return
	}
	body, status := s.readDoc(j.ID, d.Current)
	if status != http.StatusOK {
		d.Pane = pane{ID: "view", Missing: "Couldn't read " + d.Current}
		return
	}
	d.Pane = pane{ID: "view", Path: d.Current, Body: body}
}

// readDoc is the rendered Markdown of rel in the job's folder, or the status
// to answer with: 403 outside the folder, 404 when missing.
func (s *Server) readDoc(id, rel string) (template.HTML, int) {
	data, status := s.readFile(id, rel)
	if status != http.StatusOK {
		return "", status
	}
	html, err := render(id, rel, string(data))
	if err != nil {
		return "", http.StatusInternalServerError
	}
	return html, http.StatusOK
}

// readFile reads rel through os.OpenRoot, which refuses `..` and symlinks
// that leave the job's folder.
func (s *Server) readFile(id, rel string) ([]byte, int) {
	if rel == "" {
		return nil, http.StatusForbidden
	}
	root, err := os.OpenRoot(job.NewPaths(s.repo, id).JobDir)
	if err != nil {
		return nil, http.StatusNotFound
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, http.StatusNotFound
		}
		return nil, http.StatusForbidden
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, http.StatusNotFound
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes))
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	return data, http.StatusOK
}

func (s *Server) doc(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.lookup(w, r); !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	html, status := s.readDoc(r.PathValue("id"), rel)
	if status != http.StatusOK {
		http.Error(w, statusText(status, rel), status)
		return
	}
	s.render(w, "pane", pane{ID: "view", Path: rel, Body: html})
}

func statusText(status int, rel string) string {
	if status == http.StatusNotFound {
		return "no file " + rel
	}
	return "path outside the job"
}

func (s *Server) log(w http.ResponseWriter, r *http.Request) {
	j, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	// Only names the job lists: name never becomes a path of its own making.
	if !slices.Contains(logNames(job.NewPaths(s.repo, j.ID).LogsDir), name) {
		http.Error(w, "no log "+name, http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || n <= 0 {
		n = activityLines
	}
	p := s.logPane(j.ID, name)
	p.Lines = p.Lines[max(0, len(p.Lines)-min(n, maxLogLines)):]
	p.Poll = "/jobs/" + j.ID + "/log?name=" + url.QueryEscape(name) + "&lines=" + strconv.Itoa(n)
	s.render(w, "log", p)
}

// imageTypes are the files served as themselves; anything else is text.
var imageTypes = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.lookup(w, r); !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	data, status := s.readFile(r.PathValue("id"), rel)
	if status != http.StatusOK {
		http.Error(w, statusText(status, rel), status)
		return
	}
	ext := strings.ToLower(path.Ext(rel))
	ct := "text/plain; charset=utf-8"
	if imageTypes[ext] {
		ct = mime.TypeByExtension(ext)
	}
	w.Header().Set("Content-Type", ct)
	_, _ = w.Write(data) //nolint:gosec // a fixed text or image type, with nosniff
}

// act runs an action the way the CLI does, then answers with the board.
func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()
	var err error
	switch r.PathValue("action") {
	case "approve":
		if err = s.requireNoDriver(id); err == nil {
			_, err = app.Approve(ctx, s.repo, id, s.deps)
		}
	case "retry":
		if err = s.requireNoDriver(id); err == nil {
			_, err = app.Retry(ctx, s.repo, id, s.deps)
		}
	case "feedback":
		// The core stops a running driver itself, so a held lock is no reason to refuse.
		_, err = app.Feedback(ctx, s.repo, id, r.FormValue("note"), s.deps)
	case "discard":
		// The page confirms; the core never prompts.
		_, err = app.Discard(ctx, s.repo, id, s.deps)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.answerBoard(w, r)
}

// answerBoard answers an action with the board, in its place.
func (s *Server) answerBoard(w http.ResponseWriter, r *http.Request) {
	b := s.buildBoard(openLane(r))
	b.OOB = true
	w.Header().Set("HX-Retarget", "#board")
	w.Header().Set("HX-Reswap", "outerHTML")
	w.Header().Set("HX-Trigger", "actionDone")
	s.render(w, "board", b)
}

// newJob runs `factory new` in the background, as the CLI would, and
// answers with the board, where the start shows until its job is there.
func (s *Server) newJob(w http.ResponseWriter, r *http.Request) {
	feature := strings.TrimSpace(r.FormValue("feature"))
	if feature == "" {
		fail(w, &machine.CommandError{Msg: "say what to build"})
		return
	}
	argv := []string{s.deps.Self, "new", "--repo", s.repo}
	switch size := r.FormValue("size"); job.Size(size) {
	case "":
	case job.SizeSmall, job.SizeLarge:
		argv = append(argv, "--"+size)
	default:
		fail(w, &machine.CommandError{Msg: fmt.Sprintf("unknown size %q: auto, small or large", size)})
		return
	}
	argv = append(argv, "--", feature)
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	s.mu.Unlock()
	name := fmt.Sprintf("%s-%d.log", s.deps.Now().Format("060102-150405"), id)
	log := filepath.Join(job.NewPaths(s.repo, "").FactoryDir, "new", name)
	if err := s.deps.Spawner.Detach(argv, s.repo, log); err != nil {
		fail(w, err)
		return
	}
	s.mu.Lock()
	s.starts = append(s.starts, start{ID: id, Feature: feature, Log: log})
	s.mu.Unlock()
	s.answerBoard(w, r)
}

// dismissStart forgets a start, then answers with the board.
func (s *Server) dismissStart(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.PathValue("n"))
	s.mu.Lock()
	s.starts = slices.DeleteFunc(s.starts, func(st start) bool { return st.ID == n })
	s.mu.Unlock()
	s.answerBoard(w, r)
}

// requireNoDriver fails with a *job.LockError when a live driver holds the
// job's lock: a second driver would refuse to start.
func (s *Server) requireNoDriver(id string) error {
	if _, err := app.Find(s.repo, id); err != nil {
		return err
	}
	release, err := job.Acquire(job.NewPaths(s.repo, id).JobDir, os.Getpid())
	if err != nil {
		return err
	}
	release()
	return nil
}
