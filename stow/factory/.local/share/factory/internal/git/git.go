// Package git wraps the git and gh commands the factory uses.
package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/marco-souza/nixos/stow/factory/internal/proc"
)

var (
	branchNotFound = regexp.MustCompile(`(?i)not found`)
	remoteGone     = regexp.MustCompile(`(?i)remote ref does not exist`)
)

// Git runs git commands in a repo.
type Git struct {
	Exec proc.Runner
	Repo string
}

func (g *Git) git(ctx context.Context, dir string, args ...string) (proc.Result, error) {
	return proc.Run(ctx, g.Exec, append([]string{"git"}, args...), proc.Opts{Dir: dir})
}

// factoryOnly refuses destructive operations on branches the factory didn't
// create: the ones CreateWorktree marked, and proof.
func (g *Git) factoryOnly(ctx context.Context, op, branch string) error {
	// The driver pushes proof refs straight to origin from an orphan commit
	// (pushProof in internal/driver/pr.go), so CreateWorktree never marks
	// them. They carry only proof files, and only Discard deletes one, for
	// its own job id.
	if strings.HasPrefix(branch, "factory-proof/") {
		return nil
	}
	r, err := g.Exec.Run(ctx, []string{"git", "config", "--get", "branch." + branch + ".factory"}, proc.Opts{Dir: g.Repo})
	if err != nil {
		return err
	}
	if r.Code != 0 {
		return fmt.Errorf("refusing to %s %q: the factory did not create it", op, branch)
	}
	return nil
}

// gitPath is where git keeps name in dir's repo, as an absolute path.
func (g *Git) gitPath(ctx context.Context, dir, name string) (string, error) {
	r, err := g.git(ctx, dir, "rev-parse", "--git-path", name)
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(r.Stdout)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p, nil
}

// rebasing reports whether a rebase is in progress in cwd.
func (g *Git) rebasing(ctx context.Context, cwd string) (bool, error) {
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		p, err := g.gitPath(ctx, cwd, name)
		if err != nil {
			return false, err
		}
		if _, err := os.Stat(p); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// EnsureExcluded adds /.factory/ to the repo's info/exclude.
func (g *Git) EnsureExcluded(ctx context.Context) error {
	file, err := g.gitPath(ctx, g.Repo, "info/exclude")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	b, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	current := string(b)
	if slices.Contains(strings.Split(current, "\n"), "/.factory/") {
		return nil
	}
	sep := ""
	if current != "" && !strings.HasSuffix(current, "\n") {
		sep = "\n"
	}
	return os.WriteFile(file, []byte(current+sep+"/.factory/\n"), 0o600) //nolint:gosec // file comes from git rev-parse
}

// CreateWorktree fetches base and adds a worktree on a new branch from it.
func (g *Git) CreateWorktree(ctx context.Context, branch, path, base string) error {
	if _, err := g.git(ctx, g.Repo, "fetch", "origin", base); err != nil {
		return err
	}
	if _, err := g.git(ctx, g.Repo, "worktree", "add", "-b", branch, path, "origin/"+base); err != nil {
		return err
	}
	_, err := g.git(ctx, g.Repo, "config", "branch."+branch+".factory", "true")
	return err
}

// Clean reports whether cwd has no tracked or untracked changes.
func (g *Git) Clean(ctx context.Context, cwd string) (bool, error) {
	r, err := g.git(ctx, cwd, "status", "--porcelain", "--untracked-files=all")
	return strings.TrimSpace(r.Stdout) == "", err
}

// Head is the commit HEAD points at in cwd.
func (g *Git) Head(ctx context.Context, cwd string) (string, error) {
	r, err := g.git(ctx, cwd, "rev-parse", "HEAD")
	return strings.TrimSpace(r.Stdout), err
}

// AddTaskWorktree creates or reuses an isolated branch worktree from ref.
func (g *Git) AddTaskWorktree(ctx context.Context, cwd, path, branch, ref string) error {
	if _, err := os.Stat(path); err == nil {
		_, err := g.git(ctx, path, "rev-parse", "--show-toplevel")
		if err != nil {
			return fmt.Errorf("existing worker path %s is not a Git worktree: %w", path, err)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := g.git(ctx, cwd, "worktree", "add", "-b", branch, path, ref); err != nil {
		return err
	}
	_, err := g.git(ctx, g.Repo, "config", "branch."+branch+".factory", "true")
	return err
}

// RemoveTaskWorktree removes an isolated worker worktree and its local branch.
func (g *Git) RemoveTaskWorktree(ctx context.Context, path, branch string) error {
	if err := g.RemoveWorktree(ctx, path); err != nil {
		return err
	}
	_, err := g.git(ctx, g.Repo, "branch", "-D", branch)
	return err
}

// MergeBase returns the common ancestor of two revisions in cwd.
func (g *Git) MergeBase(ctx context.Context, cwd, left, right string) (string, error) {
	r, err := g.git(ctx, cwd, "merge-base", left, right)
	return strings.TrimSpace(r.Stdout), err
}

// Commits returns the commits worker branch added after base, oldest first.
func (g *Git) Commits(ctx context.Context, cwd, base string) ([]string, error) {
	r, err := g.git(ctx, cwd, "rev-list", "--reverse", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	return strings.Fields(r.Stdout), nil
}

// ChangedFiles lists files changed by a worker since base.
func (g *Git) ChangedFiles(ctx context.Context, cwd, base string) ([]string, error) {
	r, err := g.git(ctx, cwd, "diff", "--name-only", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	return strings.Fields(r.Stdout), nil
}

// ContainsCommit reports whether sha is already integrated in cwd.
func (g *Git) ContainsCommit(ctx context.Context, cwd, sha string) (bool, error) {
	argv := []string{"git", "merge-base", "--is-ancestor", sha, "HEAD"}
	r, err := g.Exec.Run(ctx, argv, proc.Opts{Dir: cwd})
	if err != nil {
		return false, err
	}
	switch r.Code {
	case 0:
		return true, nil
	case 1:
		cherry, err := g.git(ctx, cwd, "cherry", "HEAD", sha)
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(cherry.Stdout, "\n") {
			if strings.HasPrefix(line, "- "+sha) {
				return true, nil // equivalent patch was cherry-picked under a new SHA
			}
		}
		return false, nil
	default:
		return false, proc.Check(argv, r)
	}
}

// CherryPick integrates one worker commit. A conflict is aborted before it
// reaches another task or the validator.
func (g *Git) CherryPick(ctx context.Context, cwd, sha string) error {
	argv := []string{"git", "cherry-pick", sha}
	r, err := g.Exec.Run(ctx, argv, proc.Opts{Dir: cwd})
	if err != nil {
		return err
	}
	if r.Code == 0 {
		return nil
	}
	_, _ = g.git(ctx, cwd, "cherry-pick", "--abort")
	return proc.Check(argv, r)
}

// RemoveWorktreesUnder removes factory worker worktrees below root and their
// local branches, including interrupted waves.
func (g *Git) RemoveWorktreesUnder(ctx context.Context, root string) error {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		info, err := os.Stat(filepath.Join(path, ".git"))
		if err == nil && !info.IsDir() {
			paths = append(paths, path)
			return filepath.SkipDir
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	jobID := filepath.Base(filepath.Dir(root))
	if jobID == "workers" {
		jobID = filepath.Base(filepath.Dir(filepath.Dir(root)))
	}
	for _, path := range slices.Backward(paths) {
		branch, err := g.git(ctx, path, "branch", "--show-current")
		if err != nil {
			return err
		}
		name := strings.TrimSpace(branch.Stdout)
		if !strings.HasPrefix(name, "factory-worker/") || !strings.HasSuffix(name, "/"+jobID) {
			return fmt.Errorf("refusing to remove unexpected worker branch %q under %s", name, path)
		}
		if err := g.factoryOnly(ctx, "delete", name); err != nil {
			return err
		}
		if err := g.RemoveWorktree(ctx, path); err != nil {
			return err
		}
		if _, err := g.git(ctx, g.Repo, "branch", "-D", name); err != nil {
			return err
		}
	}
	return nil
}

// Ahead counts the commits of HEAD that origin/<base> does not have.
func (g *Git) Ahead(ctx context.Context, worktree, base string) (int, error) {
	r, err := g.git(ctx, worktree, "rev-list", "--count", "origin/"+base+"..HEAD")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.Stdout))
	if err != nil {
		return 0, fmt.Errorf("parse commit count %q: %w", r.Stdout, err)
	}
	return n, nil
}

// Push pushes branch to origin and sets its upstream. It never skips hooks.
func (g *Git) Push(ctx context.Context, cwd, branch string, force bool) error {
	if err := g.factoryOnly(ctx, "push", branch); err != nil {
		return err
	}
	args := []string{"push"}
	if force {
		args = append(args, "--force-with-lease")
	}
	_, err := g.git(ctx, cwd, append(args, "-u", "origin", branch)...)
	return err
}

// Rebase rebases cwd onto origin/<base>. A rebase that stops with unmerged
// paths is a conflict: it is aborted and Rebase returns conflict true. Any
// other failure is an error, with which the driver stops the job
// (internal/driver/run.go:126-129).
func (g *Git) Rebase(ctx context.Context, cwd, base string) (conflict bool, err error) {
	if _, err := g.git(ctx, cwd, "fetch", "origin", base); err != nil {
		return false, err
	}
	argv := []string{"git", "rebase", "origin/" + base}
	r, err := g.Exec.Run(ctx, argv, proc.Opts{Dir: cwd})
	if err != nil {
		return false, err
	}
	if r.Code == 0 {
		return false, nil
	}
	rebaseErr := proc.Check(argv, r)
	stopped, err := g.rebasing(ctx, cwd)
	if err != nil {
		return false, err
	}
	if !stopped {
		return false, rebaseErr
	}
	unmerged, err := g.git(ctx, cwd, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return false, err
	}
	if _, err := g.git(ctx, cwd, "rebase", "--abort"); err != nil {
		return false, err
	}
	if strings.TrimSpace(unmerged.Stdout) == "" {
		return false, rebaseErr
	}
	return true, nil
}

// RemoveWorktree removes the worktree at path.
func (g *Git) RemoveWorktree(ctx context.Context, path string) error {
	_, err := g.git(ctx, g.Repo, "worktree", "remove", "--force", path)
	return err
}

// DeleteBranch deletes branch here and on origin. A branch that is already
// gone is fine.
func (g *Git) DeleteBranch(ctx context.Context, branch string) error {
	if err := g.factoryOnly(ctx, "delete", branch); err != nil {
		return err
	}
	opts := proc.Opts{Dir: g.Repo}
	argv := []string{"git", "branch", "-D", branch}
	local, err := g.Exec.Run(ctx, argv, opts)
	if err != nil {
		return err
	}
	if local.Code != 0 && !branchNotFound.MatchString(local.Stderr) {
		return proc.Check(argv, local)
	}
	argv = []string{"git", "push", "origin", "--delete", branch}
	remote, err := g.Exec.Run(ctx, argv, opts)
	if err != nil {
		return err
	}
	if remote.Code != 0 && !remoteGone.MatchString(remote.Stderr) {
		return proc.Check(argv, remote)
	}
	return nil
}

// BranchExists reports whether branch exists here or on origin. An
// unreachable origin counts as no.
func (g *Git) BranchExists(ctx context.Context, branch string) (bool, error) {
	opts := proc.Opts{Dir: g.Repo}
	local, err := g.Exec.Run(ctx, []string{"git", "show-ref", "--verify", "--quiet", "refs/heads/" + branch}, opts)
	if err != nil {
		return false, err
	}
	if local.Code == 0 {
		return true, nil
	}
	remote, err := g.Exec.Run(ctx, []string{"git", "ls-remote", "--exit-code", "--heads", "origin", "refs/heads/" + branch}, opts)
	if err != nil {
		return false, err
	}
	return remote.Code == 0, nil
}
