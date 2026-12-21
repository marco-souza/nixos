---
name: catch-up
description: >-
  Get up to speed on a project, topic, or supplied sources. Use for
  catch-up, catch me up, what did I miss, or requests to get oriented in
  a repo. With no arguments, explore the current project and report its
  state without asking for links.
---

# Catch-up

Get the user up to speed from the best evidence available. An invocation
with no arguments means **catch me up on the current project**. The skill
instructions themselves are not a source or a topic.

## Current project

Use this path when invoked without a subject or when asked about the current
project. If the user names project files, read those first and use the rest
of the project to fill gaps.

1. **Find the project.** Start in the working directory. Find the Git root
   if available; otherwise look for nearby project docs or a manifest.
   Stay inside the project. If there is no useful local context and the
   conversation gives no subject, ask one focused question only then.
2. **Read the project docs.** Look for `AGENTS.md`, `README.md`, `PRD.md`,
   `HANDOFF.md`, `CONTEXT.md`, and `backlog.md` or their equivalents. Follow
   relevant references to plans, decisions, or design docs.
3. **Check the actual state.** Inspect `git status`, recent `git log`, and
   relevant diffs when Git is available. Spot-check entry points, manifests,
   implementation, and tests. Include untracked source when it matters.
   Separate committed work from local changes, plans from code, and
   reported verification from anything you verified yourself.
4. **Report what matters.** Explain what the project does, what's working,
   what changed, what's pending or blocked, and the most useful next step.
   Keep discovery read-only: don't modify files, start services, or install
   dependencies just to produce the brief. Skip secrets and private data.

## Explicit sources or topic

1. Read the supplied URLs and file paths (including `@file` references).
   Research any named subject. Use `gh` for GitHub PRs, issues, and repos;
   read local files directly. Note inaccessible sources and continue.
2. Follow primary sources that explain or verify key claims. Stop after
   two hops from the originals, or once new sources add nothing useful.
3. Group by subject, not by source. Keep different subjects in the order
   the user introduced them.

## Output

Start with the takeaway. Use short, concrete bullets, most important first.
Use a heading per subject when there is more than one. Cite the file paths,
commits, or URLs that support the important claims; distinguish facts from
inferences and call out gaps or conflicting evidence. Don't pad the brief
or end with a generic offer.
