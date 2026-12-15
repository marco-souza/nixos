//go:build unix

// Command fakerex stands in for `rex` in the end-to-end tests. Its state
// lives in $FAKEREX_DIR: a file per session (session-<id>) and per block
// (<block>.json, holding the command's pid), the block's output in
// <block>.out, and every call's argv in calls.log. Commands run detached in
// their own session. It supports whoami, new, window new, split, block
// inspect, block close, session inspect and kill; anything else exits 2.
// A block that was not opened with --keep-open is gone once its command exits.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const notFound = 3

type block struct {
	Pid      int    `json:"pid"`
	Session  string `json:"session"`
	KeepOpen bool   `json:"keep_open"`
}

type flags struct {
	pos  []string
	val  map[string]string
	bool map[string]bool
	cmd  []string
}

func main() {
	dir := os.Getenv("FAKEREX_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "fakerex: FAKEREX_DIR is not set")
		os.Exit(2)
	}
	//nolint:gosec // $FAKEREX_DIR is the test's own folder
	if err := os.MkdirAll(dir, 0o750); err != nil {
		fail(err)
	}
	args := os.Args[1:]
	logCall(dir, args)
	os.Exit((&rex{dir: dir}).run(args))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakerex:", err)
	os.Exit(1)
}

func logCall(dir string, args []string) {
	//nolint:gosec // $FAKEREX_DIR is the test's own folder
	f, err := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		fail(err)
	}
	_, _ = f.WriteString(strings.Join(args, " ") + "\n")
	_ = f.Close()
}

// parse splits args into positionals, flags and the command after "--".
func parse(args []string) flags {
	f := flags{val: map[string]string{}, bool: map[string]bool{}}
	withValue := map[string]bool{"-c": true, "-s": true, "-b": true, "--window": true, "--label": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			f.cmd = args[i+1:]
			return f
		case withValue[a] && i+1 < len(args):
			f.val[a] = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			k, v, has := strings.Cut(a, "=")
			if has {
				f.val[k] = v
			}
			f.bool[k] = !has || v == "true"
		default:
			f.pos = append(f.pos, a)
		}
	}
	return f
}

type rex struct{ dir string }

func (r *rex) run(args []string) int {
	switch {
	case len(args) >= 1 && args[0] == "whoami":
		fmt.Println(`{"connected": true}`)
	case len(args) >= 1 && args[0] == "new":
		return r.newSession(parse(args[1:]))
	case len(args) >= 2 && args[0] == "window" && args[1] == "new":
		return r.windowNew(parse(args[2:]))
	case len(args) >= 1 && args[0] == "split":
		return r.split(parse(args[1:]))
	case len(args) >= 2 && args[0] == "block" && args[1] == "inspect":
		return r.blockInspect(parse(args[2:]))
	case len(args) >= 2 && args[0] == "block" && args[1] == "close":
		return r.blockClose(parse(args[2:]))
	case len(args) >= 2 && args[0] == "session" && args[1] == "inspect":
		return r.sessionInspect(parse(args[2:]))
	case len(args) >= 1 && args[0] == "kill":
		return r.kill(parse(args[1:]))
	default:
		fmt.Fprintln(os.Stderr, "fakerex: unexpected call: rex "+strings.Join(args, " "))
		return 2
	}
	return 0
}

// next returns the next number of kind ("session" or "block").
func (r *rex) next(kind string) int {
	file := filepath.Join(r.dir, kind+".count")
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		fail(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		fail(err)
	}
	buf := make([]byte, 32)
	n, _ := f.Read(buf)
	c, _ := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	c++
	if _, err := f.WriteAt([]byte(strconv.Itoa(c)+"\n"), 0); err != nil {
		fail(err)
	}
	return c
}

func (r *rex) sessionFile(id string) string { return filepath.Join(r.dir, "session-"+id) }
func (r *rex) blockFile(id string) string   { return filepath.Join(r.dir, id+".json") }

func (r *rex) sessionExists(id string) bool {
	_, err := os.Stat(r.sessionFile(id))
	return err == nil
}

// start runs cmd detached as a new block of session.
func (r *rex) start(session string, f flags, keepOpen bool) (string, error) {
	if len(f.cmd) == 0 {
		return "", fmt.Errorf("no command")
	}
	id := "block:" + strconv.Itoa(r.next("block"))
	out, err := os.OpenFile(filepath.Join(r.dir, id+".out"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = out.Close() }()
	cmd := exec.Command(f.cmd[0], f.cmd[1:]...) //nolint:noctx // a test binary launching the command it was given
	cmd.Dir = f.val["-c"]
	cmd.Env = append(os.Environ(), "REX_BLOCK="+id, "REX_SESSION="+session)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	b, _ := json.Marshal(block{Pid: pid, Session: session, KeepOpen: keepOpen})
	return id, os.WriteFile(r.blockFile(id), b, 0o600)
}

func (r *rex) newSession(f flags) int {
	if len(f.pos) == 0 {
		fmt.Fprintln(os.Stderr, "fakerex: new needs a label")
		return 2
	}
	sid := "session-" + strconv.Itoa(r.next("session"))
	if err := os.WriteFile(r.sessionFile(sid), []byte(f.pos[0]), 0o600); err != nil {
		fail(err)
	}
	b, err := r.start(sid, f, true)
	if err != nil {
		fail(err)
	}
	printJSON(map[string]any{
		"session_id":      sid,
		"initial_windows": []any{map[string]any{"window_id": "window:" + sid, "block_ids": []string{b}}},
	})
	return 0
}

func (r *rex) windowNew(f flags) int {
	sid := f.val["-s"]
	if !r.sessionExists(sid) {
		fmt.Fprintln(os.Stderr, "fakerex: session not found:", sid)
		return notFound
	}
	b, err := r.start(sid, f, f.bool["--keep-open"])
	if err != nil {
		fail(err)
	}
	printJSON(map[string]any{"window_id": "window:" + b, "block_ids": []string{b}})
	return 0
}

// target is the block id, as the session -s names it. Like rex, a block is
// only found from its own session.
func (r *rex) target(id, session string) (block, bool) {
	b, ok := r.present(id)
	if !ok || b.Session != session {
		fmt.Fprintf(os.Stderr, "block target %q not found\n", id)
		return block{}, false
	}
	return b, true
}

func (r *rex) split(f flags) int {
	parent, ok := r.target(f.val["-b"], f.val["-s"])
	if !ok {
		return notFound
	}
	b, err := r.start(parent.Session, f, f.bool["--keep-open"])
	if err != nil {
		fail(err)
	}
	printJSON(map[string]any{"anchor_id": f.val["-b"], "block_ids": []string{b}, "split_ids": []string{"split:" + b}, "revision": 2})
	return 0
}

func (r *rex) readBlock(id string) (block, bool) {
	data, err := os.ReadFile(r.blockFile(id))
	if err != nil {
		return block{}, false
	}
	var b block
	return b, json.Unmarshal(data, &b) == nil
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// present is whether the block still exists: a block not kept open goes with
// its command.
func (r *rex) present(id string) (block, bool) {
	b, ok := r.readBlock(id)
	if !ok {
		return b, false
	}
	if !b.KeepOpen && !alive(b.Pid) {
		_ = os.Remove(r.blockFile(id))
		return b, false
	}
	return b, true
}

func (r *rex) blockInspect(f flags) int {
	if len(f.pos) == 0 {
		return 2
	}
	if _, ok := r.target(f.pos[0], f.val["-s"]); !ok {
		return notFound
	}
	printJSON(map[string]any{"block_id": f.pos[0]})
	return 0
}

func (r *rex) closeBlock(id string) {
	if b, ok := r.readBlock(id); ok {
		_ = syscall.Kill(-b.Pid, syscall.SIGTERM) // its own process group
		_ = os.Remove(r.blockFile(id))
	}
}

func (r *rex) blockClose(f flags) int {
	if len(f.pos) == 0 {
		return 2
	}
	if _, ok := r.target(f.pos[0], f.val["-s"]); !ok {
		return notFound
	}
	r.closeBlock(f.pos[0])
	return 0
}

func (r *rex) sessionInspect(f flags) int {
	if len(f.pos) == 0 || !r.sessionExists(f.pos[0]) {
		fmt.Fprintln(os.Stderr, "fakerex: session not found")
		return notFound
	}
	printJSON(map[string]any{"session_id": f.pos[0]})
	return 0
}

func (r *rex) kill(f flags) int {
	if len(f.pos) == 0 || !r.sessionExists(f.pos[0]) {
		fmt.Fprintln(os.Stderr, "fakerex: session not found")
		return notFound
	}
	files, _ := filepath.Glob(filepath.Join(r.dir, "block:*.json"))
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		if b, ok := r.readBlock(id); ok && b.Session == f.pos[0] {
			r.closeBlock(id)
		}
	}
	_ = os.Remove(r.sessionFile(f.pos[0]))
	return 0
}

func printJSON(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}
