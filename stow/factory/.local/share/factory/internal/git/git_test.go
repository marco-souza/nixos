package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marco-souza/nixos/stow/factory/internal/proc"
	"github.com/marco-souza/nixos/stow/factory/internal/testkit"
)

func TestMain(m *testing.M) {
	testkit.ClearGitEnv()
	os.Exit(m.Run())
}

// notFoundRunner answers `git push origin --delete` as GitHub does for a
// repo that is gone, and passes every other command through.
type notFoundRunner struct{ proc.RealRunner }

func (n notFoundRunner) Run(ctx context.Context, argv []string, o proc.Opts) (proc.Result, error) {
	if slices.Equal(argv[:min(len(argv), 4)], []string{"git", "push", "origin", "--delete"}) {
		msg := "remote: Repository not found.\nfatal: repository 'https://github.com/o/r.git/' not found\n"
		return proc.Result{Code: 128, Stderr: msg, Combined: msg}, nil
	}
	return n.RealRunner.Run(ctx, argv, o)
}

// fixture is a temp repo with a Git over it and a worktree path.
func fixture(t *testing.T) (testkit.Repo, *Git, string) {
	t.Helper()
	r := testkit.TempRepo(t)
	testkit.Git(t, r.Repo, "config", "rebase.autoStash", "false")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r, &Git{Exec: proc.RealRunner{}, Repo: r.Repo}, filepath.Join(root, "wt")
}

// commitFile writes content to name in dir and commits it.
func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, dir, "add", name)
	testkit.Git(t, dir, "commit", "-m", "edit "+name)
}

func trim(s string) string { return strings.TrimSpace(s) }

func TestFeedbackTimestampBoundary(t *testing.T) {
	since := "2026-01-02T03:04:05.500Z"
	if !atOrBefore("2026-01-02T03:04:05Z", since) {
		t.Fatal("whole-second timestamp before fractional mtime counted as new")
	}
	if atOrBefore("2026-01-02T03:04:05.900Z", since) {
		t.Fatal("later fractional timestamp counted as old")
	}
}

func TestCreateWorktree(t *testing.T) {
	r, g, wt := fixture(t)
	if err := g.CreateWorktree(t.Context(), "feat", wt, "main"); err != nil {
		t.Fatal(err)
	}
	if got, want := trim(testkit.Git(t, wt, "rev-parse", "HEAD")), trim(testkit.Git(t, r.Repo, "rev-parse", "origin/main")); got != want {
		t.Errorf("worktree HEAD = %s, want origin/main %s", got, want)
	}
	if got := trim(testkit.Git(t, wt, "branch", "--show-current")); got != "feat" {
		t.Errorf("branch = %q, want feat", got)
	}
	if got := trim(testkit.Git(t, r.Repo, "config", "--get", "branch.feat.factory")); got != "true" {
		t.Errorf("branch.feat.factory = %q, want true", got)
	}
}

func TestTaskWorktreeIntegration(t *testing.T) {
	_, g, jobWorktree := fixture(t)
	ctx := t.Context()
	if err := g.CreateWorktree(ctx, "feature/job-id", jobWorktree, "main"); err != nil {
		t.Fatal(err)
	}
	base, err := g.Head(ctx, jobWorktree)
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(filepath.Dir(jobWorktree), "worker")
	branch := "factory-worker/T1/1-1/job-id"
	if err := g.AddTaskWorktree(ctx, jobWorktree, worker, branch, base); err != nil {
		t.Fatal(err)
	}
	commitFile(t, worker, "worker.txt", "parallel work")
	sha, err := g.Head(ctx, worker)
	if err != nil {
		t.Fatal(err)
	}
	commits, err := g.Commits(ctx, worker, base)
	if err != nil || !slices.Equal(commits, []string{sha}) {
		t.Fatalf("worker commits = %v, %v; want %s", commits, err, sha)
	}
	files, err := g.ChangedFiles(ctx, worker, base)
	if err != nil || !slices.Equal(files, []string{"worker.txt"}) {
		t.Fatalf("worker files = %v, %v", files, err)
	}
	if exists, err := g.ContainsCommit(ctx, jobWorktree, sha); err != nil || exists {
		t.Fatalf("commit already integrated: %v, %v", exists, err)
	}
	if err := g.CherryPick(ctx, jobWorktree, sha); err != nil {
		t.Fatal(err)
	}
	if exists, err := g.ContainsCommit(ctx, jobWorktree, sha); err != nil || !exists {
		t.Fatalf("integrated commit not found: %v, %v", exists, err)
	}
	if err := g.RemoveTaskWorktree(ctx, worker, branch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(worker); !os.IsNotExist(err) {
		t.Fatalf("worker worktree remains: %v", err)
	}
}

func TestRemoveWorkerWorktreesUnder(t *testing.T) {
	r, g, jobWorktree := fixture(t)
	ctx := t.Context()
	if err := g.CreateWorktree(ctx, "feature/job-id", jobWorktree, "main"); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(r.Repo, ".factory", "jobs", "job-id", "workers")
	worker := filepath.Join(root, "T1")
	branch := "factory-worker/1-1/T1/job-id"
	if err := g.AddTaskWorktree(ctx, jobWorktree, worker, branch, "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := g.RemoveWorktreesUnder(ctx, root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(worker); !os.IsNotExist(err) {
		t.Fatalf("worker worktree remains: %v", err)
	}
	if branches := trim(testkit.Git(t, r.Repo, "branch", "--list", branch)); branches != "" {
		t.Fatalf("worker branch remains: %s", branches)
	}
}

func TestPush(t *testing.T) {
	t.Run("marked branch reaches origin, force replaces it", func(t *testing.T) {
		r, g, wt := fixture(t)
		ctx := t.Context()
		if err := g.CreateWorktree(ctx, "feat", wt, "main"); err != nil {
			t.Fatal(err)
		}
		commitFile(t, wt, "a.txt", "one")
		if err := g.Push(ctx, wt, "feat", false); err != nil {
			t.Fatal(err)
		}
		old := trim(testkit.Git(t, wt, "rev-parse", "HEAD"))
		if got := trim(testkit.Git(t, r.Origin, "rev-parse", "feat")); got != old {
			t.Fatalf("origin feat = %s, want %s", got, old)
		}
		testkit.Git(t, wt, "commit", "--amend", "-m", "amended")
		amended := trim(testkit.Git(t, wt, "rev-parse", "HEAD"))
		err := g.Push(ctx, wt, "feat", false)
		var ee *proc.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("Push without force = %v, want *proc.ExitError", err)
		}
		if got := trim(testkit.Git(t, r.Origin, "rev-parse", "feat")); got != old {
			t.Errorf("origin feat = %s after a refused push, want %s", got, old)
		}
		if err := g.Push(ctx, wt, "feat", true); err != nil {
			t.Fatal(err)
		}
		if got := trim(testkit.Git(t, r.Origin, "rev-parse", "feat")); got != amended {
			t.Errorf("origin feat = %s after force, want %s", got, amended)
		}
	})
	t.Run("unmarked branch is refused", func(t *testing.T) {
		r, g, _ := fixture(t)
		testkit.Git(t, r.Repo, "branch", "plain")
		err := g.Push(t.Context(), r.Repo, "plain", false)
		if err == nil || !strings.Contains(err.Error(), "the factory did not create it") {
			t.Fatalf("Push = %v, want the factory did not create it", err)
		}
		if out := testkit.Git(t, r.Origin, "branch", "--list", "plain"); trim(out) != "" {
			t.Errorf("origin has plain: %q", out)
		}
	})
}

func TestDeleteBranch(t *testing.T) {
	// listed reports whether git lists branch in dir.
	listed := func(t *testing.T, dir, branch string) bool {
		return trim(testkit.Git(t, dir, "branch", "--list", branch)) != ""
	}
	// made makes branch with CreateWorktree and drops its worktree, as
	// Discard does, so git can delete the branch.
	made := func(t *testing.T, g *Git, wt, branch string) {
		t.Helper()
		if err := g.CreateWorktree(t.Context(), branch, wt, "main"); err != nil {
			t.Fatal(err)
		}
		if err := g.RemoveWorktree(t.Context(), wt); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("pushed branch is gone here and on origin", func(t *testing.T) {
		r, g, wt := fixture(t)
		made(t, g, wt, "feat")
		if err := g.Push(t.Context(), r.Repo, "feat", false); err != nil {
			t.Fatal(err)
		}
		if err := g.DeleteBranch(t.Context(), "feat"); err != nil {
			t.Fatal(err)
		}
		if listed(t, r.Repo, "feat") || listed(t, r.Origin, "feat") {
			t.Error("feat still exists")
		}
	})
	t.Run("never pushed branch is gone locally", func(t *testing.T) {
		r, g, wt := fixture(t)
		made(t, g, wt, "feat")
		if err := g.DeleteBranch(t.Context(), "feat"); err != nil {
			t.Fatal(err)
		}
		if listed(t, r.Repo, "feat") {
			t.Error("feat still exists locally")
		}
	})
	t.Run("origin's delete failure is an error", func(t *testing.T) {
		r, g, wt := fixture(t)
		g.Exec = notFoundRunner{}
		made(t, g, wt, "feat")
		err := g.DeleteBranch(t.Context(), "feat")
		var ee *proc.ExitError
		if !errors.As(err, &ee) || !strings.Contains(err.Error(), "Repository not found") {
			t.Fatalf("DeleteBranch = %v, want *proc.ExitError holding Repository not found", err)
		}
		if listed(t, r.Repo, "feat") {
			t.Error("feat still exists locally")
		}
	})
	t.Run("unmarked branch is refused", func(t *testing.T) {
		r, g, _ := fixture(t)
		testkit.Git(t, r.Repo, "branch", "plain")
		testkit.Git(t, r.Repo, "push", "origin", "plain")
		err := g.DeleteBranch(t.Context(), "plain")
		if err == nil || !strings.Contains(err.Error(), "the factory did not create it") {
			t.Fatalf("DeleteBranch = %v, want the factory did not create it", err)
		}
		if !listed(t, r.Repo, "plain") || !listed(t, r.Origin, "plain") {
			t.Error("plain was deleted")
		}
	})
	t.Run("proof ref is gone from origin", func(t *testing.T) {
		r, g, _ := fixture(t)
		tree := trim(testkit.Git(t, r.Repo, "hash-object", "-t", "tree", "/dev/null"))
		commit := trim(testkit.Git(t, r.Repo, "commit-tree", tree, "-m", "proof"))
		testkit.Git(t, r.Repo, "push", "origin", commit+":refs/heads/factory-proof/job1")
		if err := g.DeleteBranch(t.Context(), "factory-proof/job1"); err != nil {
			t.Fatal(err)
		}
		if listed(t, r.Origin, "factory-proof/job1") {
			t.Error("proof ref still on origin")
		}
	})
}

func TestRebase(t *testing.T) {
	// setup makes a worktree on feat holding a commit on shared.txt, with a
	// base that has shared.txt too.
	setup := func(t *testing.T) (testkit.Repo, *Git, string) {
		t.Helper()
		r, g, wt := fixture(t)
		commitFile(t, r.Repo, "shared.txt", "base\n")
		testkit.Git(t, r.Repo, "push", "origin", "main")
		if err := g.CreateWorktree(t.Context(), "feat", wt, "main"); err != nil {
			t.Fatal(err)
		}
		return r, g, wt
	}
	inProgress := func(t *testing.T, wt string) bool {
		for _, n := range []string{"rebase-merge", "rebase-apply"} {
			p := trim(testkit.Git(t, wt, "rev-parse", "--git-path", n))
			if !filepath.IsAbs(p) {
				p = filepath.Join(wt, p)
			}
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
		return false
	}

	t.Run("clean rebase", func(t *testing.T) {
		r, g, wt := setup(t)
		commitFile(t, wt, "mine.txt", "mine\n")
		commitFile(t, r.Repo, "other.txt", "other\n")
		testkit.Git(t, r.Repo, "push", "origin", "main")
		conflict, err := g.Rebase(t.Context(), wt, "main")
		if conflict || err != nil {
			t.Fatalf("Rebase = %v, %v, want false, nil", conflict, err)
		}
		testkit.Git(t, wt, "merge-base", "--is-ancestor", "origin/main", "HEAD")
	})
	t.Run("conflict is aborted", func(t *testing.T) {
		r, g, wt := setup(t)
		commitFile(t, wt, "shared.txt", "mine\n")
		before := trim(testkit.Git(t, wt, "rev-parse", "HEAD"))
		commitFile(t, r.Repo, "shared.txt", "theirs\n")
		testkit.Git(t, r.Repo, "push", "origin", "main")
		conflict, err := g.Rebase(t.Context(), wt, "main")
		if !conflict || err != nil {
			t.Fatalf("Rebase = %v, %v, want true, nil", conflict, err)
		}
		if got := trim(testkit.Git(t, wt, "rev-parse", "HEAD")); got != before {
			t.Errorf("HEAD = %s, want %s", got, before)
		}
		if inProgress(t, wt) {
			t.Error("a rebase is still in progress")
		}
	})
	t.Run("dirty tree is an error, not a conflict", func(t *testing.T) {
		r, g, wt := setup(t)
		commitFile(t, wt, "mine.txt", "mine\n")
		before := trim(testkit.Git(t, wt, "rev-parse", "HEAD"))
		commitFile(t, r.Repo, "other.txt", "other\n")
		testkit.Git(t, r.Repo, "push", "origin", "main")
		if err := os.WriteFile(filepath.Join(wt, "mine.txt"), []byte("dirty\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		conflict, err := g.Rebase(t.Context(), wt, "main")
		var ee *proc.ExitError
		if conflict || !errors.As(err, &ee) {
			t.Fatalf("Rebase = %v, %v, want false, *proc.ExitError", conflict, err)
		}
		if b, _ := os.ReadFile(filepath.Join(wt, "mine.txt")); string(b) != "dirty\n" {
			t.Errorf("mine.txt = %q, the change is lost", b)
		}
		if got := trim(testkit.Git(t, wt, "rev-parse", "HEAD")); got != before {
			t.Errorf("HEAD = %s, want %s", got, before)
		}
	})
	t.Run("missing base is an error", func(t *testing.T) {
		_, g, wt := setup(t)
		conflict, err := g.Rebase(t.Context(), wt, "nope")
		if conflict || err == nil {
			t.Fatalf("Rebase = %v, %v, want false and an error", conflict, err)
		}
	})
}
