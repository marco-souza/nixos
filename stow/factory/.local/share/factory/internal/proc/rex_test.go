//go:build unix

package proc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

// rexRunner answers rex calls from a table keyed by the first words of the
// call, and records every argv. A call it has no answer for exits 0 with {}.
type rexRunner struct {
	calls   [][]string
	answers map[string]Result
	// fail, when set, is the error of every call: rex could not start.
	fail error
}

func (r *rexRunner) Run(_ context.Context, argv []string, _ Opts) (Result, error) {
	r.calls = append(r.calls, argv)
	if r.fail != nil {
		return Result{}, r.fail
	}
	key := strings.Join(argv[1:], " ")
	for prefix, res := range r.answers {
		if strings.HasPrefix(key, prefix) {
			return res, nil
		}
	}
	return Result{Stdout: "{}"}, nil
}

// find returns the calls whose argv starts with the words of prefix.
func (r *rexRunner) find(prefix string) [][]string {
	var out [][]string
	for _, c := range r.calls {
		if strings.HasPrefix(strings.Join(c[1:], " "), prefix) {
			out = append(out, c)
		}
	}
	return out
}

const newSessionJSON = `{"session_id": "s1", "initial_windows": [{"window_id": "w0", "block_ids": ["block:0"]}]}`

func rexSetup(t *testing.T, answers map[string]Result) (RexSpawner, *rexRunner, job.Paths) {
	t.Helper()
	repo := t.TempDir()
	p := job.NewPaths(repo, "j")
	for _, d := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	rr := &rexRunner{answers: answers}
	return RexSpawner{Repo: repo, Self: "factory", Exec: rr}, rr, p
}

func rexReq(p job.Paths, window string) SpawnRequest {
	return SpawnRequest{
		JobID: "j", Window: window, Cwd: p.JobDir, Command: "echo hi",
		ScriptFile: filepath.Join(p.RunDir, window+".sh"), LogFile: filepath.Join(p.LogsDir, window+".log"),
		DoneFile: filepath.Join(p.DoneDir, window),
	}
}

func readBlockFile(t *testing.T, file string) blockRef {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var r blockRef
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRexStartNewSession(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{
		"new ":        {Stdout: newSessionJSON},
		"window new ": {Stdout: `{"window_id": "w1", "block_ids": ["block:7"]}`},
	})
	req := rexReq(p, "builder")
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"rex", "new", "factory-j", "-c", p.JobDir, "--window", "driver", "--json", "--", "bash", "-c", "exec sleep infinity"},
		{"rex", "window", "new", "-s", "s1", "builder", "-c", p.JobDir, "--focus=false", "--keep-open", "--json", "--", "bash", req.ScriptFile},
	}
	if !reflect.DeepEqual(rr.calls, want) {
		t.Errorf("calls =\n%q\nwant\n%q", rr.calls, want)
	}
	if b, _ := os.ReadFile(p.RexSession()); strings.TrimSpace(string(b)) != "s1" {
		t.Errorf("rex.session = %q", b)
	}
	if got := readBlockFile(t, filepath.Join(p.RunDir, "builder.block")); got != (blockRef{Block: "block:7", Done: req.DoneFile}) {
		t.Errorf("builder.block = %+v", got)
	}
	if got := readBlockFile(t, filepath.Join(p.RunDir, "driver.block")); got != (blockRef{Block: "block:0", Placeholder: true}) {
		t.Errorf("driver.block = %+v", got)
	}
}

func TestRexStartReusesLiveSession(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{"window new ": {Stdout: `{"block_ids": ["block:7"]}`}})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background(), rexReq(p, "builder")); err != nil {
		t.Fatal(err)
	}
	if len(rr.find("new ")) != 0 || len(rr.find("session inspect s1 --json")) != 1 {
		t.Errorf("calls = %q", rr.calls)
	}
}

func TestRexStartStaleSession(t *testing.T) {
	// rex says not found with exit 3, or in its message.
	for name, inspect := range map[string]Result{
		"exit 3":    {Code: 3},
		"not found": {Code: 1, Stderr: "Error: session \"gone\" not found\n"},
	} {
		t.Run(name, func(t *testing.T) {
			s, rr, p := rexSetup(t, map[string]Result{
				"session inspect": inspect,
				"new ":            {Stdout: `{"session_id": "s2", "initial_windows": [{"block_ids": ["block:0"]}]}`},
				"window new ":     {Stdout: `{"block_ids": ["block:7"]}`},
			})
			if err := os.WriteFile(p.RexSession(), []byte("gone\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.Start(context.Background(), rexReq(p, "builder")); err != nil {
				t.Fatal(err)
			}
			if len(rr.find("new factory-j")) != 1 {
				t.Errorf("no new session: %q", rr.calls)
			}
			if b, _ := os.ReadFile(p.RexSession()); strings.TrimSpace(string(b)) != "s2" {
				t.Errorf("rex.session = %q, want s2", b)
			}
			if w := rr.find("window new -s s2 builder"); len(w) != 1 {
				t.Errorf("window not in the new session: %q", rr.calls)
			}
		})
	}
}

// A rex hiccup (a timeout, a busy server) is not a gone session: Start fails
// instead of forking the job into a second session.
func TestRexStartSessionInspectFails(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{
		"session inspect": {Code: 1, Stderr: "Error: request timed out\n", Combined: "Error: request timed out\n"},
		"new ":            {Stdout: newSessionJSON},
	})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Start(context.Background(), rexReq(p, "builder"))
	if err == nil || !strings.Contains(err.Error(), "request timed out") {
		t.Fatalf("err = %v, want the inspect failure", err)
	}
	if len(rr.find("new ")) != 0 || len(rr.find("window new ")) != 0 {
		t.Errorf("acted on a session it could not inspect: %q", rr.calls)
	}
	if b, _ := os.ReadFile(p.RexSession()); strings.TrimSpace(string(b)) != "s1" {
		t.Errorf("rex.session = %q, want s1", b)
	}
}

// Only rex saying the block is not found means the agent is gone; any other
// failure keeps it alive, and the driver's timeout still bounds the wait.
func TestRexIsAliveOnRexFailure(t *testing.T) {
	tests := []struct {
		name    string
		inspect Result
		fail    error
		want    bool
	}{
		{"exit 3", Result{Code: 3}, nil, false},
		{"not found message", Result{Code: 1, Stderr: "block target \"block:1\" not found\n"}, nil, false},
		{"timeout", Result{Code: 1, Stderr: "Error: request timed out\n"}, nil, true},
		{"rex won't start", Result{}, errors.New("exec: rex: not found in $PATH"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, rr, p := rexSetup(t, map[string]Result{"block inspect": tt.inspect})
			rr.fail = tt.fail
			if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.writeBlock("j", "a", blockRef{Block: "block:1", Done: filepath.Join(p.DoneDir, "a")}); err != nil {
				t.Fatal(err)
			}
			if got := s.IsAlive("j", "a"); got != tt.want {
				t.Errorf("IsAlive = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRexStartChildSplits(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{"split ": {Stdout: `{"block_ids": ["block:9"]}`}, "window new ": {Stdout: `{"block_ids": ["block:8"]}`}})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBlock("j", "builder-general", blockRef{Block: "block:5"}); err != nil {
		t.Fatal(err)
	}
	req := rexReq(p, "builder-child")
	req.Parent = "builder-general"
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"rex", "split", "-s", "s1", "-b", "block:5", "--split=below", "--focus=false", "--keep-open", "-c", p.JobDir,
		"--label", "builder-child", "--json", "--", "bash", req.ScriptFile,
	}
	if got := rr.find("split "); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("split calls = %q, want %q", got, want)
	}
	if got := readBlockFile(t, filepath.Join(p.RunDir, "builder-child.block")); got.Block != "block:9" {
		t.Errorf("block = %+v", got)
	}

	// No block file for the parent: a window of its own.
	req = rexReq(p, "orphan")
	req.Parent = "nobody"
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rr.find("split ")) != 1 || len(rr.find("window new -s s1 orphan")) != 1 {
		t.Errorf("calls = %q", rr.calls)
	}
}

func TestRexStartInteractive(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{"window new ": {Stdout: `{"block_ids": ["block:7"]}`}})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := rexReq(p, "attach")
	req.Interactive = true
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	want := []string{"rex", "window", "new", "-s", "s1", "attach", "-c", p.JobDir, "--focus=true", "--json", "--", "bash", req.ScriptFile}
	if got := rr.find("window new "); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestRexIsAlive(t *testing.T) {
	s, rr, p := rexSetup(t, nil)
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(p.DoneDir, "a")
	if err := s.writeBlock("j", "a", blockRef{Block: "block:1", Done: done}); err != nil {
		t.Fatal(err)
	}
	if !s.IsAlive("j", "a") {
		t.Error("block exists, no done file: want alive")
	}
	if got := rr.find("block inspect -s s1 block:1 --json"); len(got) != 1 {
		t.Errorf("calls = %q", rr.calls)
	}
	if err := os.WriteFile(done, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.IsAlive("j", "a") {
		t.Error("done file present: want not alive")
	}
	if err := os.Remove(done); err != nil {
		t.Fatal(err)
	}
	rr.answers = map[string]Result{"block inspect": {Code: 3}}
	if s.IsAlive("j", "a") {
		t.Error("inspect exit 3: want not alive")
	}
	if s.IsAlive("j", "missing") {
		t.Error("no block file: want not alive")
	}
	rr.answers, rr.calls = nil, nil
	if err := os.Remove(p.RexSession()); err != nil {
		t.Fatal(err)
	}
	if s.IsAlive("j", "a") || len(rr.calls) != 0 {
		t.Errorf("no rex.session: want not alive without calling rex, calls = %q", rr.calls)
	}
	s.Kill("j", "a")
	if len(rr.calls) != 0 {
		t.Errorf("no rex.session: Kill called rex: %q", rr.calls)
	}
	if _, err := os.Stat(filepath.Join(p.RunDir, "a.block")); !os.IsNotExist(err) {
		t.Errorf("no rex.session: a.block still there: %v", err)
	}
}

func TestRexKillRemovesBlockFile(t *testing.T) {
	s, rr, p := rexSetup(t, nil)
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBlock("j", "a", blockRef{Block: "block:1"}); err != nil {
		t.Fatal(err)
	}
	s.Kill("j", "a")
	if len(rr.find("block close -s s1 block:1")) != 1 {
		t.Errorf("calls = %q", rr.calls)
	}
	if _, err := os.Stat(filepath.Join(p.RunDir, "a.block")); !os.IsNotExist(err) {
		t.Errorf("a.block still there: %v", err)
	}
}

// Killing a window closes its subagents' blocks (<window>.*) too, not a
// sibling whose name only starts the same.
func TestRexKillTakesSubagents(t *testing.T) {
	s, rr, p := rexSetup(t, nil)
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for w, b := range map[string]string{"a": "block:1", "a.helper-1": "block:2", "a-2": "block:3"} {
		if err := s.writeBlock("j", w, blockRef{Block: b}); err != nil {
			t.Fatal(err)
		}
	}
	s.Kill("j", "a")
	for _, c := range []struct {
		block string
		want  int
	}{{"block:1", 1}, {"block:2", 1}, {"block:3", 0}} {
		if got := len(rr.find("block close -s s1 " + c.block)); got != c.want {
			t.Errorf("closes of %s = %d, want %d; calls = %q", c.block, got, c.want, rr.calls)
		}
	}
	if _, err := os.Stat(filepath.Join(p.RunDir, "a.helper-1.block")); !os.IsNotExist(err) {
		t.Errorf("a.helper-1.block still there: %v", err)
	}
}

func TestRexKillAgentsSkipsDriver(t *testing.T) {
	s, rr, p := rexSetup(t, nil)
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for w, b := range map[string]string{"driver": "block:0", "a": "block:1", "b": "block:2"} {
		if err := s.writeBlock("j", w, blockRef{Block: b}); err != nil {
			t.Fatal(err)
		}
	}
	s.KillAgents("j")
	if len(rr.find("block close -s s1 block:1")) != 1 || len(rr.find("block close -s s1 block:2")) != 1 || len(rr.find("block close -s s1 block:0")) != 0 {
		t.Errorf("calls = %q", rr.calls)
	}
	if _, err := os.Stat(filepath.Join(p.RunDir, "driver.block")); err != nil {
		t.Errorf("driver.block gone: %v", err)
	}
}

func TestRespawnDriverNeverClosesSelf(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{"window new ": {Stdout: `{"block_ids": ["block:11"]}`}})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBlock("j", "driver", blockRef{Block: "block:3"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BLOCK", "block:3")
	if err := s.RespawnDriver("j", p.JobDir, "factory run j"); err != nil {
		t.Fatal(err)
	}
	if got := rr.find("block close"); len(got) != 0 {
		t.Errorf("closed: %q", got)
	}
	want := []string{
		"rex", "window", "new", "-s", "s1", "driver", "-c", p.JobDir, "--focus=false", "--json", "--",
		"bash", "-c", "factory run j 2>&1 | tee -a " + Shq(filepath.Join(p.LogsDir, "driver.log")),
	}
	if got := rr.find("window new "); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("window calls = %q, want %q", got, want)
	}
	if got := readBlockFile(t, filepath.Join(p.RunDir, "driver.block")); got.Block != "block:11" {
		t.Errorf("driver.block = %+v", got)
	}
}

func TestRespawnDriverReplacesOldAndPlaceholder(t *testing.T) {
	// Another terminal's driver is closed; the placeholder of a new session too.
	s, rr, p := rexSetup(t, map[string]Result{"window new ": {Stdout: `{"block_ids": ["block:11"]}`}})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBlock("j", "driver", blockRef{Block: "block:3"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BLOCK", "block:99")
	if err := s.RespawnDriver("j", p.JobDir, "factory run j"); err != nil {
		t.Fatal(err)
	}
	if len(rr.find("block close -s s1 block:3")) != 1 {
		t.Errorf("old driver not closed: %q", rr.calls)
	}

	rr.calls = nil
	if err := s.writeBlock("j", "driver", blockRef{Block: "block:0", Placeholder: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.RespawnDriver("j", p.JobDir, "factory run j"); err != nil {
		t.Fatal(err)
	}
	if len(rr.calls) < 3 || rr.calls[len(rr.calls)-1][1] != "block" || rr.calls[len(rr.calls)-1][5] != "block:0" {
		t.Errorf("placeholder not closed after the new driver opened: %q", rr.calls)
	}
}

// buildFakeRex builds fakerex as `rex` on PATH, with a fresh FAKEREX_DIR, and
// returns that folder.
func buildFakeRex(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "rex"), "./internal/testkit/fakerex") //nolint:noctx // test setup
	build.Dir = filepath.Join(root, "..", "..")
	if msg, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakerex: %v\n%s", err, msg)
	}
	state := t.TempDir()
	t.Setenv("FAKEREX_DIR", state)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return state
}

// TestFakeRexLifecycle drives the real fakerex through RexSpawner.
func TestFakeRexLifecycle(t *testing.T) {
	state := buildFakeRex(t)

	repo := testkit.TempRepo(t).Repo
	p := job.NewPaths(repo, "j")
	for _, d := range []string{p.RunDir, p.LogsDir, p.DoneDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	s := RexSpawner{Repo: repo, Self: "factory", Exec: RealRunner{}}
	req := rexReq(p, "quick")
	req.Command = "echo hi"
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// Ends the session's placeholder and driver, which would sleep on.
	t.Cleanup(func() {
		if b, err := os.ReadFile(p.RexSession()); err == nil {
			_, _ = RealRunner{}.Run(context.Background(), []string{"rex", "kill", strings.TrimSpace(string(b))}, Opts{})
		}
	})
	if !until(func() bool { _, ok := ReadExitCode(req.DoneFile); return ok }) {
		t.Fatal("the run script never wrote its exit code")
	}
	if s.IsAlive("j", "quick") {
		t.Error("finished agent is alive")
	}
	sleeper := rexReq(p, "sleeper")
	sleeper.Command = "sleep 30"
	if err := s.Start(context.Background(), sleeper); err != nil {
		t.Fatal(err)
	}
	if !s.IsAlive("j", "sleeper") {
		t.Fatal("sleeper not alive")
	}
	s.KillAgents("j")
	if s.IsAlive("j", "sleeper") {
		t.Error("sleeper alive after KillAgents")
	}
	if err := s.RespawnDriver("j", p.JobDir, "sleep 30"); err != nil {
		t.Fatal(err)
	}
	if !s.IsAlive("j", "driver") {
		t.Error("driver not alive")
	}
	if b, _ := os.ReadFile(filepath.Join(state, "calls.log")); !strings.Contains(string(b), "window new -s session-1 quick") {
		t.Errorf("calls.log = %s", b)
	}
}

func TestFakeRexBlockCommandsNeedTheirSession(t *testing.T) {
	_ = buildFakeRex(t)
	rex := func(args ...string) Result {
		t.Helper()
		r, err := RealRunner{}.Run(context.Background(), append([]string{"rex"}, args...), Opts{})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := rex("new", "x", "-c", t.TempDir(), "--window", "driver", "--json", "--", "sleep", "30")
	var c created
	if err := json.Unmarshal([]byte(r.Stdout), &c); err != nil {
		t.Fatal(err)
	}
	sid, blk := c.SessionID, c.InitialWindows[0].BlockIDs[0]
	for _, args := range [][]string{
		{"block", "inspect", blk, "--json"},
		{"block", "inspect", "-s", "other", blk, "--json"},
		{"block", "close", blk},
		{"split", "-b", blk, "--json", "--", "true"},
	} {
		if r := rex(args...); r.Code != 3 || !strings.Contains(r.Stderr, `block target "`+blk+`" not found`) {
			t.Errorf("rex %v: code %d, stderr %q", args, r.Code, r.Stderr)
		}
	}
	if r := rex("block", "inspect", "-s", sid, blk, "--json"); r.Code != 0 {
		t.Errorf("inspect with its session: %+v", r)
	}
	if r := rex("block", "close", "-s", sid, blk); r.Code != 0 {
		t.Errorf("close with its session: %+v", r)
	}
	rex("kill", sid)
}

func TestRexStartStaleParentFallsBackToWindow(t *testing.T) {
	s, rr, p := rexSetup(t, map[string]Result{
		"split ":      {Code: 3},
		"window new ": {Stdout: `{"block_ids": ["block:8"]}`},
	})
	if err := os.WriteFile(p.RexSession(), []byte("s1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.writeBlock("j", "parent", blockRef{Block: "block:5"}); err != nil {
		t.Fatal(err)
	}
	req := rexReq(p, "child")
	req.Parent = "parent"
	if err := s.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(rr.find("split ")) != 1 || len(rr.find("window new -s s1 child")) != 1 {
		t.Errorf("calls = %q", rr.calls)
	}
	if got := readBlockFile(t, filepath.Join(p.RunDir, "child.block")); got.Block != "block:8" {
		t.Errorf("child.block = %+v", got)
	}
}
