---
name: implement-tasks
description: >
  Read a tasks.json file, resolve dependencies, and run each task as a pi
  subagent in its own Rex pane, wave by wave.
  Use when a tasks.json exists and needs execution.
  Do NOT use when there is no tasks.json (use implement instead).
---

# Implement Tasks

Execute a `tasks.json` plan wave by wave, respecting dependencies. Each task
runs as a separate `pi` process in its own Rex pane, so the user can watch it.

## When to Use

- A `tasks.json` exists
- The user says "implement the tasks" or "execute the plan"

## When NOT to Use

- No `tasks.json` → Use `prd-to-tasks` first
- Single-file change → Use `implement` directly

## Prerequisites

- `rex` and `pi` on PATH. Load the `rex` skill for anything not covered here.
- `jq` for reading `tasks.json`.

## Workflow

### 1. Validate the Task Graph

Read `tasks.json` and check, before running anything:

- Task IDs are unique.
- Every `dependencies` entry names an existing task.
- Every `phase` is a key in `phases`.
- There are no cycles.

**If validation fails**, stop and report the issues.

### 2. Plan the Waves

Group tasks into waves: wave 1 has no dependencies, and each later wave depends
only on earlier waves. Show the plan to the user:

| Wave | Tasks      | Deps       |
| ---- | ---------- | ---------- |
| 1    | T001, T002 | (none)     |
| 2    | T003, T004 | T001       |
| 3    | T005       | T002, T003 |

### 3. Write a Prompt per Task

Write `tasks/<ID>.md` for each task. It must stand alone: title, description,
acceptance criteria, the relevant parts of the PRD, and the instruction to stop
when the criteria are met and not touch unrelated files.

### 4. Spawn the Wave (NEVER implement directly)

**This skill is a pure orchestrator. It never writes code itself.** Start one
pane per ready task, in the background, and save each block ID:

```bash
rex run --label T001 --focus=false --keep-open -c "$PWD" --json \
  -- bash -c 'set -o pipefail; pi -p "$(cat tasks/T001.md)" 2>&1 | tee tasks/T001.out' \
  | jq -r '.block_ids[0]'
```

Add `--model <model>` to `pi` when the task needs a stronger or cheaper model.

### 5. Monitor

```bash
rex wait <block-id> --for 10m     # exit status of that task's pi; 0 is success
rex capture -b <block-id> --trim | tail -20   # peek at live output
rex block ls --json               # every pane and its label
```

Wait on every block in the wave. Start the next wave only when all of them
exit 0 and pass step 6.

### 6. Verify Completion

After each task, check its acceptance criteria against the code, not against
the subagent's claims:

```text
✅ T001: Set up project structure
  - ✓ Directory structure matches conventions
  - ✓ Type definitions compile
```

### 7. Handle Failures

If a task fails or misses its criteria:

1. **Diagnose**: read `tasks/<ID>.out`. Is it a code bug, missing info, or a design flaw?
2. **If fixable:** update `tasks/<ID>.md` and spawn it again.
3. **If blocked:** use `grill-with-docs` to ask the user.
4. **If a dependency was wrong:** fix the dependency first, then retry.

### 8. Report

Report progress after each wave, and finish with:

```text
All [N] tasks complete. Acceptance criteria verified.
```

## Key Rules

- **Don't skip dependencies.** Never start a task before its dependencies pass.
- **Verify acceptance criteria** before moving on.
- **Report blockers.** If a task can't proceed, explain why.
- **Never implement directly.** Always delegate to pi subagents in Rex panes.
