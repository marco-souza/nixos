---
name: factory
description: >
  Drive the factory CLI and Rex job console. Use for /factory <feature>,
  /factory status, or /factory approve|feedback|unblock|run|discard|logs.
  Routes confirmed requirements to a short or long circuit, or delivers a
  report without a PR. Explicit feedback starts a new cycle or queues at a
  safe checkpoint.
---

# Factory

The factory is the `factory` CLI. This skill only runs it and reports back.
Run each command with Bash from the repo the user is in, and report the output
in a few lines. Never edit `.factory/` files by hand.

If `factory` is not found, tell the user to run `mise run install` in
`stow/factory/.local/share/factory` of their nixos checkout (you never run it).

| User types | Run |
| --- | --- |
| `/factory <feature>` | `factory new -- "<feature>"`; add requested flags |
| `/factory answer <job> [<text>]` | `factory answer <job> -- "<text>"`; omit text for the prompt |
| `/factory status` | `factory status` |
| `/factory approve <job>` | `factory approve <job>`; marks human review complete but never merges |
| `/factory feedback <job> [<note>]` | `factory feedback <job> -- "<note>"`; queues while running |
| `/factory unblock <job> <decision>` | `factory unblock <job> -- "<decision>"` |
| `/factory run <job>` | `factory run <job>`; retries or resumes a paused job |
| `/factory logs <job> [<role>]` | `factory logs <job> [<role>]` |
| `/factory discard <job>` | confirm with the user first, then `factory discard <job> --yes` |

Pass the feature or note as one argument. If it contains double quotes,
`$`, backticks or newlines, write it to a temp file and pass `"$(cat <file>)"`
instead of pasting it into the command.

Never edit `.factory.json` to change one job's base. Lines that start with `!`
or `✗` are warnings and errors: always pass them on, word for word.

## The grill

`factory new` creates the job and prints the first requirements question; each
`factory answer` prints the next. **You relay: the user answers here, in this
chat, and never opens another session.** Never tell them to attach to anything.

1. Run `factory new` (or `factory answer`) in the background if your Bash tool
   can (Claude: `run_in_background: true`, you are told when it ends);
   otherwise with a 15 minute timeout. A turn is a model run and takes 1 to 12
   minutes. While it runs it prints a heartbeat every 30 s
   (`… <job>: requirements running 2m30s, last: <tool>`); when the user asks,
   read the latest one from its output and pass it on.
2. The output ends with `QUESTION for <job>:` and a question (`Why:` and
   numbered `Options:`). First print the whole question in the chat, word for
   word, with its `Why:` and options. Never shorten it, above all a playback.
   If you have AskUserQuestion, then ask it there: a short form of the
   question, a header of 12 characters at most, its options as the choices
   (recommended first). Otherwise wait for the user's reply. Send the chosen
   option's full text from the question, or the user's own words.
3. Run `factory answer <job> -- "<answer>"` the same way. Repeat from step 2
   until the output says `requirements written`.
4. Tell the user the job id and that you'll report when it needs them
   (`factory status`).

The answer is the user's, verbatim. Never answer a question yourself. If a turn
fails, report the error line and stop. `factory answer <job>` (no text) shows the
pending question again.

When `factory status` shows a job waiting on `grill` (a design question or PR
feedback sent it back), start the same loop with `factory answer <job>`.

When a job stopped on a failure (a blocked step, a missing access), show the
user the reason. Their decision goes to `factory unblock <job> -- "<decision>"`,
which reruns only that step; `factory feedback` would start a whole new cycle.

## Rex console

After the chat grill is confirmed, each new job opens a
`factory-<job>-<repo-hash>` Rex session. Use `factory status` to list jobs
and route reasons. Rex's Factory
palette actions can show status, reopen, worker logs, approve, send feedback,
retry, unblock and discard. The discard action confirms before removing
anything. Human approval never merges the PR.

Closing a running job's Rex session pauses its driver and workers; the saved
job state and completed checkpoints remain. `factory run <job>` reopens the
session and resumes. A Rex timeout or connection error is not proof that the
session closed, so never retry a launch solely because of a connection error.
