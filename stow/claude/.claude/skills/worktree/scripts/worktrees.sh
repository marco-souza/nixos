#!/usr/bin/env bash
# Lists the current repo's outdated worktrees. Pass --remove to delete them.
# Stale: clean, unused, no open PR, and either its PR is merged/closed or it has been idle for idle_days.
# Branches are never deleted, so commits always survive, pushed or not.
# ponytail: PRs are looked up with gh, so GitHub only; elsewhere everything is kept.
idle_days=7
git rev-parse --git-dir >/dev/null || exit 1
cwds=$(lsof -d cwd -Fn 2>/dev/null) # folders that running processes are in
git worktree list --porcelain | sed -n 's/^worktree //p' | tail -n +2 | while IFS= read -r w; do
  why=
  b=$(git -C "$w" branch --show-current 2>/dev/null)
  if [ ! -d "$w" ]; then why="folder is gone, see git worktree prune"
  elif [ -z "$b" ]; then why="no branch"
  elif [ -e "$(git -C "$w" rev-parse --absolute-git-dir)/locked" ]; then why="locked"
  elif grep -qF "n$w" <<<"$cwds"; then why="in use by a running process"
  elif ! s=$(git -C "$w" status --porcelain) || [ -n "$s" ]; then why="uncommitted changes"
  elif ! prs=$(cd "$w" && gh pr list --head "$b" --state all --json number,state,headRefOid --jq '.[] | "\(.state) \(.headRefOid) #\(.number)"' </dev/null 2>/dev/null); then why="could not check PRs with gh"
  elif grep -q '^OPEN' <<<"$prs"; then why="open PR"
  else
    # last commit, checkout or rebase in this worktree; the commit date would make a fresh worktree look old
    t=$(git -C "$w" reflog -1 --date=unix --format=%gd 2>/dev/null | sed -n 's/.*@{\([0-9]*\)}.*/\1/p')
    now=$(date +%s); idle=$(( (now - ${t:-$now}) / 86400 ))
    done=
    # git cherry compares patches, so a branch rebased before the merge still matches
    while read -r state sha num; do
      [ -n "$sha" ] && c=$(git -C "$w" cherry "$sha" HEAD 2>/dev/null) && ! grep -q '^+' <<<"$c" && done="PR $num $state" && break
    done <<<"$prs"
    [ -n "$done" ] || [ "$idle" -ge "$idle_days" ] || why="no finished PR, active $idle days ago"
  fi
  if [ -n "$why" ]; then echo "keep   $w ($why)"; continue; fi
  note="${done:-no finished PR}, idle $idle days"
  n=$(git -C "$w" rev-list --count HEAD --not --remotes)
  [ "$n" -gt 0 ] && note="$note, $n unpushed commits stay on the branch"
  env=$(git -C "$w" ls-files -oi --exclude-standard --directory | grep -E '(^|/)\.env' | paste -sd ' ' -)
  [ -n "$env" ] && note="$note, DELETES $env"
  echo "STALE  $(du -sh "$w" | cut -f1)  $w ($note)"
  if [ "$1" = --remove ]; then git worktree remove "$w" && echo "       removed (branch $b kept)"; fi
done
