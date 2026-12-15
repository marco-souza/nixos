package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

func TestMain(m *testing.M) {
	testkit.ClearGitEnv()
	os.Exit(m.Run())
}

type fakeRunner struct {
	calls [][]string
	res   Result
	err   error
}

func (f *fakeRunner) Run(_ context.Context, argv []string, _ Opts) (Result, error) {
	f.calls = append(f.calls, argv)
	return f.res, f.err
}

func TestExitError(t *testing.T) {
	var lines []string
	for i := 1; i <= 25; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i), "")
	}
	argv := []string{"git", "push"}
	err := Check(argv, Result{Code: 3, Combined: strings.Join(lines, "\n")})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("Check = %v, want *ExitError", err)
	}
	var tail []string
	for i := 6; i <= 25; i++ {
		tail = append(tail, fmt.Sprintf("line %d", i))
	}
	want := "git push failed (exit 3): line 25\n\n" + strings.Join(tail, "\n")
	if ee.Error() != want {
		t.Errorf("Error() =\n%s\nwant\n%s", ee.Error(), want)
	}
	if ee.Code != 3 || strings.Count(ee.Tail, "\n") != TailLines-1 {
		t.Errorf("Code=%d, tail lines=%d", ee.Code, strings.Count(ee.Tail, "\n")+1)
	}
	if Check(argv, Result{}) != nil {
		t.Error("exit 0 must not be an error")
	}
	if got := (&ExitError{Cmd: argv, Code: 1}).Error(); got != "git push failed (exit 1)" {
		t.Errorf("no output: %q", got)
	}
}

func TestRealRunnerCombinedOrder(t *testing.T) {
	r, err := RealRunner{}.Run(context.Background(),
		[]string{"bash", "-c", "echo one; sleep 0.1; echo two >&2; sleep 0.1; echo three; exit 4"}, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Code != 4 || r.Stdout != "one\nthree\n" || r.Stderr != "two\n" || r.Combined != "one\ntwo\nthree\n" {
		t.Errorf("got %+v", r)
	}
	if _, err := (RealRunner{}).Run(context.Background(), []string{"/no/such/binary"}, Opts{}); err == nil {
		t.Error("a missing binary must be an error")
	}
}

func TestNotify(t *testing.T) {
	tests := []struct {
		goos string
		want []string
	}{
		{"darwin", []string{"osascript", "-e", `display notification "say \"hi\"" with title "T"`}},
		{"linux", []string{"notify-send", "--", "T", `say "hi"`}},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			f := &fakeRunner{res: Result{Code: 1}, err: errors.New("no notifier")}
			var bell bytes.Buffer
			Notify(context.Background(), f, tt.goos, &bell, "T", `say "hi"`)
			if len(f.calls) != 1 || strings.Join(f.calls[0], "\x00") != strings.Join(tt.want, "\x00") {
				t.Errorf("calls = %q, want %q", f.calls, tt.want)
			}
			if bell.String() != "\x07" {
				t.Errorf("bell = %q", bell.String())
			}
		})
	}
	var bell bytes.Buffer
	f := &fakeRunner{}
	Notify(context.Background(), f, "windows", &bell, "T", "m")
	if len(f.calls) != 0 || bell.String() != "\x07" {
		t.Errorf("windows: calls=%q bell=%q", f.calls, bell.String())
	}
}

func TestWriteRunScript(t *testing.T) {
	f := t.TempDir() + "/a.sh"
	s, err := WriteRunScript("/bin/factory", SpawnRequest{
		Cwd: "/w'x", Command: "echo hi", ScriptFile: f, LogFile: "/l", DoneFile: "/d", Tail: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "#!/usr/bin/env bash\nset -o pipefail\n" +
		`cd '/w'\''x' || { echo 97 > '/d'; exit 97; }` + "\n" +
		"mkdir -p '" + f + ".tmp' && export TMPDIR='" + f + ".tmp' PLAYWRIGHT_MCP_OUTPUT_DIR='" + f + ".tmp'/playwright\n" +
		`echo hi 2>&1 | tee -a '/l' | '/bin/factory' tail --format claude` + "\n" +
		`status="${PIPESTATUS[0]}"` + "\n" +
		"rm -rf '" + f + ".tmp'\n" +
		`echo "$status" > '/d'` + "\n"
	if s != want {
		t.Errorf("script =\n%s\nwant\n%s", s, want)
	}
}

func TestWriteRunScriptEnvAndInteractive(t *testing.T) {
	f := t.TempDir() + "/a.sh"
	req := SpawnRequest{
		Cwd: "/w", Command: "claude", ScriptFile: f, LogFile: "/l", DoneFile: "/d", Tail: "claude",
		Env: map[string]string{"B_VAR": "it's", "A_VAR": "1"},
	}
	s, err := WriteRunScript("/bin/factory", req)
	if err != nil {
		t.Fatal(err)
	}
	exports := "export A_VAR='1'\nexport B_VAR='it'\\''s'\n"
	if !strings.Contains(s, exports) || !strings.Contains(s, "tee -a '/l' | '/bin/factory' tail --format claude") {
		t.Errorf("script =\n%s", s)
	}

	req.Interactive = true
	s, err = WriteRunScript("/bin/factory", req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "tee") || strings.Contains(s, "tail") || strings.Contains(s, "PIPESTATUS") {
		t.Errorf("interactive script pipes:\n%s", s)
	}
	want := exports + "claude\nstatus=\"$?\"\nrm -rf '" + f + ".tmp'\necho \"$status\" > '/d'\n"
	if !strings.HasSuffix(s, want) {
		t.Errorf("interactive script =\n%s\nwant suffix\n%s", s, want)
	}
}

func TestRunScriptScratch(t *testing.T) {
	dir := t.TempDir()
	script, out, done := dir+"/a.sh", dir+"/out", dir+"/done"
	sp := InlineSpawner{Exec: RealRunner{}}
	err := sp.Start(context.Background(), SpawnRequest{
		Cwd: dir, ScriptFile: script, LogFile: dir + "/log", DoneFile: done,
		Command: `printf '%s\n' "$TMPDIR" "$PLAYWRIGHT_MCP_OUTPUT_DIR" > ` + Shq(out) + `; touch "$TMPDIR/x"; exit 3`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, ok := ReadExitCode(done); !ok || code != 3 {
		t.Errorf("exit code = %d, %v; want 3", code, ok)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := script + ".tmp\n" + script + ".tmp/playwright\n"
	if string(b) != want {
		t.Errorf("env = %q, want %q", b, want)
	}
	if _, err := os.Stat(script + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("scratch folder must be gone: %v", err)
	}
}

func TestShq(t *testing.T) {
	if got := Shq("it's"); got != `'it'\''s'` {
		t.Errorf("got %s", got)
	}
}

func TestWaitPaused(t *testing.T) {
	start := time.Unix(0, 0)
	now := start
	o := WaitOptions{
		Timeout: 10 * time.Second, Poll: time.Second, Now: func() time.Time { return now },
		Sleep:  func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
		Paused: func() bool { return now.Sub(start) <= 15*time.Second },
	}
	// Done at 20 s: 15 s paused, 5 s counted.
	ok, err := WaitForFile(context.Background(), func() bool { return now.Sub(start) >= 20*time.Second }, o)
	if err != nil || !ok {
		t.Fatalf("got %v, %v; want done: the paused time does not count", ok, err)
	}
	// Once the pause ends, the timeout runs: 10 s after the first 15 s.
	now = start
	if ok, _ := WaitForFile(context.Background(), func() bool { return false }, o); ok {
		t.Error("want timeout")
	}
	if got := now.Sub(start); got != 25*time.Second {
		t.Errorf("timed out at %v, want 25s", got)
	}
}

func TestRunTTY(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	code, err := RunTTY(context.Background(), []string{"sh", "-c", "pwd -P > out; exit 3"}, dir)
	if err != nil || code != 3 {
		t.Fatalf("got %d, %v; want 3", code, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != dir {
		t.Errorf("ran in %q, want %q", got, dir)
	}
	if _, err := RunTTY(context.Background(), []string{"/no/such/binary"}, dir); err == nil {
		t.Error("want a start error")
	}
}

// markerScript writes an interactive script owning marker with token
// "mine", where marker holds held, and runs it. It returns the script.
func markerScript(t *testing.T, command, held string) (script, marker, done string) {
	t.Helper()
	dir := t.TempDir()
	marker, done = filepath.Join(dir, "x.attached"), filepath.Join(dir, "done")
	if err := os.WriteFile(marker, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	req := SpawnRequest{
		Cwd: dir, Command: command, ScriptFile: filepath.Join(dir, "a.sh"), DoneFile: done,
		Interactive: true, Marker: marker, MarkerToken: "mine",
	}
	script, err := WriteRunScript("factory", req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (RealRunner{}).Run(context.Background(), []string{"bash", req.ScriptFile}, Opts{}); err != nil {
		t.Fatal(err)
	}
	return script, marker, done
}

func TestRunScriptMarkerText(t *testing.T) {
	s, marker, done := markerScript(t, "true", "mine")
	tmp := Shq(filepath.Join(filepath.Dir(marker), "a.sh") + ".tmp")
	own := `[ "$(cat ` + Shq(marker) + ` 2>/dev/null)" = 'mine' ] && rm -f ` + Shq(marker)
	// A hangup or kill removes its own marker and exits: no done file.
	if want := "set -o pipefail\ntrap " + Shq(own+"; rm -rf "+tmp+"; exit 129") + " HUP TERM\n"; !strings.Contains(s, want) {
		t.Errorf("script =\n%s\nwant\n%s", s, want)
	}
	// After the done file, so a waiting driver never sees the marker gone first.
	if want := "echo \"$status\" > " + Shq(done) + "\n" + own + "\n"; !strings.HasSuffix(s, want) {
		t.Errorf("script =\n%s\nwant suffix\n%s", s, want)
	}
}

func TestRunScriptMarker(t *testing.T) {
	tests := []struct {
		name, command, held string
		markerGone, done    bool
	}{
		{"exit removes its own marker", "(exit 4)", "mine", true, true},
		{"exit leaves a newer marker", "(exit 4)", "newer", false, true},
		{"hangup removes its own marker, no done file", "kill -HUP $$", "mine", true, false},
		{"hangup leaves a newer marker, no done file", "kill -HUP $$", "newer", false, false},
		{"kill leaves a newer marker, no done file", "kill -TERM $$", "newer", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, marker, done := markerScript(t, tt.command, tt.held)
			data, err := os.ReadFile(marker)
			switch {
			case tt.markerGone && !os.IsNotExist(err):
				t.Errorf("marker left behind: %q, %v", data, err)
			case !tt.markerGone && (err != nil || string(data) != tt.held):
				t.Errorf("marker = %q, %v; want %q untouched", data, err, tt.held)
			}
			code, ok := ReadExitCode(done)
			switch {
			case tt.done && (!ok || code != 4):
				t.Errorf("exit code = %d, %v; want 4", code, ok)
			case !tt.done && ok:
				t.Errorf("a killed script wrote a done file: %d", code)
			}
		})
	}
}

func TestRunScriptTrapOnlyWithMarker(t *testing.T) {
	dir := t.TempDir()
	s, err := WriteRunScript("factory", SpawnRequest{
		Cwd: dir, Command: "true", ScriptFile: filepath.Join(dir, "a.sh"), DoneFile: filepath.Join(dir, "d"), Interactive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "trap") {
		t.Errorf("script without a marker traps:\n%s", s)
	}
}
