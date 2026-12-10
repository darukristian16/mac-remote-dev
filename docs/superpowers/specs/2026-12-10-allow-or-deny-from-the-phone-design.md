# Allow or Deny from the Phone (issue 23): design

Status: approved by the owner, 2026-12-10.

## Why

A Claude session that asks for permission stops until someone answers. Today the owner has to open its Terminal screen, or walk to the Host for a session started in Ghostty. The Sessions board should let the owner answer from the row.

## Goals

- A row under **Needs you** shows the whole command, with **Deny** and **Allow**.
- It works for sessions started anywhere on the Host, including Ghostty and Termius.
- Fail safe: if the Console is off, slow, restarted or unsure, no decision is made and the terminal keeps asking. Nothing is ever allowed by default.

## Not in this work

- Buttons on notifications. They come with issue 17.
- "Always allow". Only allow once, or deny.
- A reason typed with Deny, or editing the command before allowing it.

## Anti-goals

- Allowing a command the owner could not read whole.
- A tap that answers a different prompt from the one on screen.

## Approaches

1. **The `PermissionRequest` hook waits and prints the decision (chosen).** Claude Code's own mechanism. The terminal prompt stays usable while the hook waits.
2. **The Console presses keys in the tmux pane.** Needs the screen to be read to know what is being asked, a wrong key can hit another prompt, and Ghostty sessions are out of reach. Rejected.

## What was measured (claude 2.1.341, 2026-12-10)

With a synchronous `PermissionRequest` hook:

- The terminal prompt shows while the hook waits.
- Hook prints `allow` → the prompt closes and the tool runs. `deny` takes a `message`.
- Hook prints `deny` first → the prompt closes, the tool does not run, Claude reads the message and carries on to `Stop`.
- Hook prints nothing → the prompt stays.
- The hook's `cwd` follows a `cd` made earlier in the session.
- The hook's input has no `tool_use_id`. `PreToolUse` and `PostToolUse` have one.

Answering in the terminal first:

| Terminal answer | Waiting hook | Hook events afterwards | Hook's later decision |
|---|---|---|---|
| Yes | keeps running | `PostToolUse` once the tool has **finished**, then the rest | ignored (`allow` and `deny` both seen) |
| No | killed by Claude | none | the tool never ran |
| Esc | killed by Claude | none | the tool never ran |

After No, the transcript's last entry is `[Request interrupted by user for tool use]`, which the board's interrupt fallback already reads.

Two cases where waiting would break "the terminal keeps asking":

- **Background subagents** (two at once): the terminal shows **no prompt** while the hooks wait. It appears as soon as the hooks give up. The hook's input carries `agent_id`; the main session's does not.
- **`claude -p`**: the hook runs and the whole run stalls until it gives up, with no prompt anywhere. The hook's environment has `CLAUDE_CODE_SESSION_ATTENDED=0` (`CLAUDE_CODE_ENTRYPOINT=sdk-cli`); in a terminal it is `1` (`cli`).

Measured on 2026-12-11:

- A subagent asked to run in the foreground also carried `agent_id` (claude 2.1.341 ran it as a background agent anyway).
- A `claude -p` started with `CLAUDE_CODE_SESSION_ATTENDED=1` and `CLAUDE_CODE_ENTRYPOINT=cli` already in its environment still gave its hook `0` / `sdk-cli`.
- The `permission_prompt` `Notification` fires about 6 s into the wait, while the hook still waits.

Not measured: the VS Code extension and the Desktop app.

## What the owner sees

At 393 px:

```
Needs you
┌──────────────────────────────────────┐
│ ▣  shop · Started 14:02 · 3f9a       │
│    ▲ Needs you · Manual · 1 min      │
│    Asks to run in ~/dev/shop:        │
│    ┌────────────────────────────────┐│
│    │ npm run build &&               ││
│    │ npm run deploy -- --prod       ││
│    └────────────────────────────────┘│
│               [ Deny ]    [ Allow ]  │
└──────────────────────────────────────┘
```

- The command is shown in a monospace block, wrapped, never cut. Claude's `description` of it is not shown in its place: the owner approves the command itself.
- It wraps as in a terminal, so what is drawn cannot be mistaken for another command: every space takes a cell, a line breaks only when full (in the middle of a word if need be), a wrapped line continues with a hanging indent, and a real new line has a gap above it. The folder breaks the same way, with every space shown.
- The folder the command runs in (the hook's `cwd`, with the home folder written `~`) is shown whole, wrapped. *(My call: the same command means different things in different folders.)* The confirm sheet shows it too.
- **Deny** is one tap.
- **Allow** opens a confirm sheet that shows the command again with an **Allow** button. *(Owner's decision.)*
- The buttons are disabled while the Host is unreachable, and for half a second after they appear or may have moved, so a row that moves under the thumb is not answered by accident. The sheet's **Allow** waits the same half second.
- After a tap the buttons show a spinner until the Console replies. The session then moves to **Working** with the line "Sent Allow from the Console" or "Sent Deny from the Console", and follows the hooks from there. It says "sent" because a terminal answer may have got there first. *(My call.)*
- If the prompt is already gone: "That prompt was already answered or timed out."
- The same row appears on the Project screen.

### When there are no buttons

The row looks as it does today. A session the Console started opens its Terminal screen; for others the row says "Answer in the terminal on the Host."

- The prompt comes from a subagent, or the run is not attended (see above).
- The tool is not `Bash`. *(My call: for an edit or a write, the whole change cannot be shown in a row.)*
- The command is longer than 600 characters or 12 lines. *(My call.)*
- The command contains control or invisible characters other than newline and tab, so what is shown could differ from what runs. *(My call.)*
- The command or the folder has stacked combining marks (one that is not on a letter, or more than two in a row), which can paint over the line above.
- The input has fields other than `command`, `description`, `timeout` and `run_in_background` (for example one that turns the sandbox off). *(My call.)*

## How it works

### Hook setup

- `PermissionRequest` gets its own entry: `'<console>' hook --wait`, **not** async, `timeout` 600.
- Every other event stays as it is: `'<console>' hook`, async, timeout 5.
- `internal/hooksetup` has to recognise both commands as its own, to replace and uninstall them. Re-running setup rewrites `~/.claude/settings.json` once, with a backup.
- Sessions already running keep the old async entry, which never waits, so they show no buttons until restarted.

### `console hook --wait`

- Waits only if `CLAUDE_CODE_SESSION_ATTENDED` is `1` and the input has no `agent_id`. Otherwise it reports the event as `console hook` does and exits at once.
- Sends the event to a new path on the Host-only socket, `POST /ask`, and waits for the answer, at most 595 s.
- Prints a decision only when the answer is exactly allow or deny. Anything else (Console off, connection dropped, error, timeout, unexpected body) prints nothing. Exit code 0 always.
- Deny sends the message "Denied from the Console by the owner."

### The Console

- `/ask` applies the event to the board as `/hook` does now (Needs you), then, if the command can be shown, holds the request open and remembers it under a new random id. Otherwise it answers at once with no decision.
- The session in the API gains `ask: {id, command, folder}`. With several waiting, the oldest is shown, then the next.
- While a prompt is held, the session stays under **Needs you**, whatever other events arrive.
- `POST /api/sessions/answer` with `{id, ask, decision}` releases that one held request. If that `ask` id is no longer waiting: 409. The id ties a tap to one prompt.
- Waiting prompts live in memory only. Neither they nor the session's line while one waits are written to `sessions.json` (the line is saved as "Asks to use Bash"), so no dead button comes back after a restart. This does not keep every command off disk: the board's ordinary one-line tool descriptions, which contain the command when Claude gives no description, are saved as before, including a prompt's line once it is no longer held.

### When a waiting prompt is dropped

The held request is released with no decision, and the buttons go away, when:

- the hook's connection closes (No or Esc in the terminal, or the process died);
- a `PostToolUse` or `PostToolUseFailure` arrives with the prompt's tool call id (taken from the `PreToolUse` just before it with the same command, since the prompt itself has none);
- `Stop`, `StopFailure`, `UserPromptSubmit`, `SessionStart` or `SessionEnd` arrives for the session;
- the board's fallbacks move the session off Needs you, or the session ends;
- 590 s pass.

A `Notification` of type `permission_prompt` does not drop it: it is about the prompt that is still waiting. Events are matched to the session as today (by id, then by tmux pane, so `/clear` is covered).

### Known limit

If the owner answers **Yes** in the terminal and the command then runs for a long time, nothing tells the Console until it finishes, so the buttons stay on the board that long. A tap then does nothing: Claude ignores it. Deny does **not** stop a command that is already running.

## Safety

Anyone who reaches the Console can already run any command through a Claude session's terminal (ADR 0006), so these buttons give no new power. The endpoint has the same guards as every other change: tailnet rule, device allow-list, Origin check, JSON only. The socket is readable by the owner's user only.

If a future Claude Code stops setting `CLAUDE_CODE_SESSION_ATTENDED`, no hook waits: the buttons disappear and everything else works as today.

## Documents to change with the code

- ADR 0006: the paragraph saying a hook prints nothing, and the last consequence ("deferred to its own issue").
- ADR 0003: record that Allow asks for a confirmation.
- SPEC, "Session status (hooks)" and the hooks testing paragraph.
- Runbook: what was seen on the Host and Phone.
- Issue 23: notification buttons move to after issue 17.

## Tests

- `console hook --wait`: prints the decision for allow and for deny; prints nothing and exits 0 when the Console is off, drops the connection, times out or answers junk; exits at once when the run is not attended or the prompt is a subagent's.
- `console hook` without `--wait` still prints nothing for every event, including `PermissionRequest`.
- API: a waiting prompt appears on the session; answering releases it; a wrong or stale id is 409; each drop rule above removes it; nothing about it reaches `sessions.json`.
- Which commands get buttons: each rule in "When there are no buttons".
- Setup: both entries installed, an old install upgraded, a second run changes nothing, uninstall removes both.
- Browser: the row, Deny, Allow, the 409 message, the too-long case.
- By hand with real `claude`: Allow and Deny from the Phone for a Console session and a Ghostty session. Both must report `CLAUDE_CODE_SESSION_ATTENDED=1` when started the real way (the probes did not go through launchd or Ghostty); if not, the buttons silently never appear.

## Left to the builder

Names, exact spacing and styling (following `docs/design/DESIGN.md`), and how the held requests are stored.

## Decided by the owner

**Allow asks for a confirmation** (a sheet showing the command); Deny is one tap. A command that has run cannot be undone, so this keeps ADR 0003. The other option, one tap with an exception in ADR 0003, was rejected.
