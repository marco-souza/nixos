package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/deps"
	"github.com/marco-souza/nixos/stow/factory/internal/git"
	"github.com/marco-souza/nixos/stow/factory/internal/job"
	"github.com/marco-souza/nixos/stow/factory/internal/machine"
)

var feedbackName = regexp.MustCompile(`^feedback-(\d+)\.md$`)

// Feedback records only explicitly sent comments and notes. A running job
// gets a durable outbox item; its driver applies queued items at a checkpoint.
func Feedback(ctx context.Context, repo, id, note string, d deps.Deps) (job.Job, error) {
	cur, err := findJob(repo, id)
	if err != nil {
		return job.Job{}, err
	}
	if cur.Stage == job.StageDiscarded {
		return job.Job{}, &machine.CommandError{Msg: fmt.Sprintf("cannot send feedback: %s is discarded", id)}
	}
	paths := job.NewPaths(repo, id)
	since, err := latestFeedbackTime(paths)
	if err != nil {
		return job.Job{}, err
	}
	var comments []git.PRComment
	if cur.PR != "" {
		comments, err = d.GH.CommentsSince(ctx, cur.PR, since)
		if err != nil {
			return job.Job{}, err
		}
	}
	text := strings.TrimSpace(note)
	if len(comments) == 0 && text == "" {
		return job.Job{}, &machine.CommandError{Msg: "nothing new to send"}
	}

	active := cur.Stage != job.StageDone && cur.Stage != job.StageDiscarded && d.Spawner.IsAlive(id, "driver")
	k, err := queueFeedback(paths, id, comments, text)
	if err != nil {
		return job.Job{}, err
	}
	if active {
		cur.FeedbackQueued = true
		cur.PendingFeedback++
		return cur, nil
	}

	// A dead or waiting driver cannot apply the outbox itself. Stop stale
	// workers before changing job.json, then apply every queued item together.
	d.Spawner.Kill(id, "driver")
	d.Spawner.KillAgents(id)
	if cur.Spawner == "rex" {
		for _, worker := range cur.Running {
			if d.Spawner.IsAlive(id, worker) {
				return job.Job{}, fmt.Errorf("cannot confirm Rex worker %s stopped; feedback remains queued", worker)
			}
		}
	}
	queued, err := pendingFeedback(paths)
	if err != nil {
		return job.Job{}, err
	}
	var parts []string
	for _, q := range queued {
		b, err := os.ReadFile(q)
		if err != nil {
			return job.Job{}, err
		}
		parts = append(parts, strings.TrimSpace(string(b)))
	}
	combined := strings.Join(parts, "\n\n---\n\n") + "\n"
	file := paths.Feedback(k)
	if err := writeAtomic(file, []byte(combined)); err != nil {
		return job.Job{}, err
	}
	if cur.PR != "" {
		isDraft, err := d.GH.IsDraft(ctx, cur.PR)
		if err != nil {
			return job.Job{}, err
		}
		if !isDraft {
			if err := d.GH.ToDraft(ctx, cur.PR); err != nil {
				return job.Job{}, err
			}
		}
	}
	// A completed job holds no slot, so another job may have taken its ports.
	slot := cur.Slot
	if cur.Stage == job.StageDone && job.HeldSlots(repo)[cur.Slot] {
		slot = job.NextSlot(repo)
	}
	next, err := transition(repo, id, machine.Command{Kind: machine.CmdFeedback, File: file}, d, func(j *job.Job) {
		j.Running = []string{}
		j.Slot = slot
		j.FeedbackCount = k
	})
	if err != nil {
		return job.Job{}, err
	}
	for _, q := range queued {
		_ = os.Remove(q)
	}
	next.PendingFeedback = 0
	return next, restartDriver(next, d, repo)
}

func latestFeedbackTime(paths job.Paths) (string, error) {
	var latest time.Time
	for _, dir := range []string{paths.JobDir, paths.FeedbackQueueDir()} {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			if entry.IsDir() || !feedbackName.MatchString(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return "", err
			}
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
	}
	if latest.IsZero() {
		return "", nil
	}
	return latest.UTC().Format(time.RFC3339Nano), nil
}

func feedbackNumbers(paths job.Paths) (int, error) {
	maxNumber := 0
	for _, dir := range []string{paths.JobDir, paths.FeedbackQueueDir()} {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		for _, entry := range entries {
			if m := feedbackName.FindStringSubmatch(entry.Name()); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil {
					maxNumber = max(maxNumber, n)
				}
			}
		}
	}
	return maxNumber, nil
}

func queueFeedback(paths job.Paths, id string, comments []git.PRComment, note string) (int, error) {
	if err := os.MkdirAll(paths.FeedbackQueueDir(), 0o750); err != nil {
		return 0, err
	}
	for {
		maxNumber, err := feedbackNumbers(paths)
		if err != nil {
			return 0, err
		}
		k := maxNumber + 1
		file := paths.PendingFeedback(k)
		text := renderFeedback(id, k, comments, note)
		if err := writeExclusive(file, []byte(text)); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return 0, err
		}
		return k, nil
	}
}

func writeExclusive(file string, data []byte) error {
	tmp := fmt.Sprintf("%s.tmp-%d-%d", file, os.Getpid(), time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return werr
	}
	err = os.Link(tmp, file)
	_ = os.Remove(tmp)
	return err
}

func pendingFeedback(paths job.Paths) ([]string, error) {
	entries, err := os.ReadDir(paths.FeedbackQueueDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && feedbackName.MatchString(entry.Name()) {
			files = append(files, filepath.Join(paths.FeedbackQueueDir(), entry.Name()))
		}
	}
	sort.Slice(files, func(i, j int) bool {
		return queuedNumber(files[i]) < queuedNumber(files[j])
	})
	return files, nil
}

func queuedNumber(file string) int {
	m := feedbackName.FindStringSubmatch(filepath.Base(file))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func writeAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // file is derived from a validated job ID
		return err
	}
	return os.Rename(tmp, file)
}

func renderFeedback(id string, k int, comments []git.PRComment, note string) string {
	parts := []string{fmt.Sprintf("# Feedback %d for %s", k, id)}
	if len(comments) > 0 {
		parts = append(parts, "## PR comments")
	}
	for _, c := range comments {
		where := ""
		if c.Path != "" {
			where = " on " + c.Path
			if c.Line != 0 {
				where += fmt.Sprintf(":%d", c.Line)
			}
		}
		author := c.Author
		if author == "" {
			author = "unknown"
		}
		parts = append(parts, "### @"+author+where, strings.TrimRight(c.Body, " \t\r\n"))
	}
	if note != "" {
		parts = append(parts, "## Note", note)
	}
	return strings.Join(parts, "\n\n") + "\n"
}
