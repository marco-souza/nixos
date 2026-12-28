---
name: worktree
description: Manage git worktrees in any repo, including those left behind by AI coding agents (Claude Code, Codex, Cursor, Factory and others). Use for /worktree ls, /worktree cleanup and /worktree help, and when the user asks to list, clean up or prune worktrees, asks which ones are safe to delete, or is low on disk space because of worktrees or their node_modules.
argument-hint: "[ls | cleanup | help]"
---

# Worktree

| Command             | Does                                                        |
| ------------------- | ----------------------------------------------------------- |
| `/worktree ls`      | List worktrees: stale or kept, and why. Changes nothing.    |
| `/worktree cleanup` | List them, ask, then remove the stale ones. Keeps branches. |
| `/worktree help`    | Show this table.                                            |

No argument means `ls`. For an unknown one, show the table. For a request in plain words, pick the matching command.

A worktree is stale when nobody is working in it any more: no uncommitted changes, no running process, no lock, no open
PR, and either its PR is merged or closed, or nothing was committed or checked out there for 7 days. Unpushed commits and
`.env` files don't make it active: commits stay on the branch, and `.env` files are flagged in the list.

`scripts/worktrees.sh` (path relative to this file) decides that from git and GitHub, not from folder names, so it doesn't
matter which tool created the worktree or where. Run it from inside the target repo.

## ls

Run `scripts/worktrees.sh`. It prints `STALE <size> <path> (<why>)` or `keep <path> (<reason>)`. Show the result with
the reasons, stale first.

## cleanup

1. Run `ls` and show the result. If nothing is stale, say so and stop.
2. Ask before removing, even though the user typed `cleanup`: they haven't seen the list yet. Mention that ignored files
   (`node_modules`, build output, local databases) are deleted too, and name every `.env` file marked `DELETES` so the
   user can copy it first. Don't print its contents.
3. After a yes, run `scripts/worktrees.sh --remove`. If they want only some, run `git worktree remove <path>` for those.
4. Report what was removed and any errors. To restore one: `git worktree add <path> <branch>`.

## Kept worktrees

Leave these unless the user names one. Then say what would be lost and let them decide:

- `uncommitted changes`: show `git status --short`. These are lost for good.
- `open PR`, `no finished PR, active N days ago`: still in progress. The branch keeps the commits.
- `no branch`: commits made there may be on no branch. Check `git branch -a --contains HEAD` in the worktree.
- `in use by a running process`, `locked`: an agent or dev server may be working there. Find out which one first.
- `could not check PRs with gh`: `gh` is missing, signed out, or the repo isn't on GitHub. `git branch --merged <base>`
  finds merged branches, but not squash merges.

Don't use `--force` or `rm -rf` to get past a refusal: the refusal means there is something to lose.
