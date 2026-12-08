# Claude Code runs inside the Console, in a terminal

Supersedes ADR 0001's choice of the Claude app and Remote Control for steering Claude sessions.

Claude sessions now run inside the Console: each one is the real `claude` CLI in a tmux session of its own (`cs-<id>`, so each client can look at a different Claude session and every client of one sees the same screen), shown on the Phone and Laptop through a terminal screen (xterm.js over a WebSocket), with a Sessions board that shows every session's status. Remote Control and the Claude app are no longer used. The reason is privacy: while Remote Control is connected, the session transcript (messages, Claude's replies and tool activity) is stored on Anthropic's servers and listed on claude.ai/code; without it, the transcript stays on the Host (`~/.claude/projects/`). Prompts and model output still reach Anthropic's API, because that is where the model runs; nothing in this design changes that.

A terminal, not our own chat UI. ADR 0001's argument against a custom client still holds: a chat UI built on headless Claude Code (stream-json or the Agent SDK) would rebuild what Anthropic ships and would always lag behind it (slash commands, plan mode, permission prompts, new releases). A terminal running the real CLI has every feature on day one. The Console adds only what a terminal lacks on a phone: a board of sessions with their status, a key bar and a composer for input, and notifications.

Status comes from Claude Code hooks, not from reading the screen. The Console installs a small set of hooks in the owner's `~/.claude/settings.json` (merged, backed up first), so sessions started anywhere on the Host, including Ghostty and Termius, appear on the board. The Console starts Claude with `--session-id`, so the id it shows is the one hooks report. The hook is the Console executable in a `hook` mode: it reads the event, adds the tmux pane it runs in (`$TMUX_PANE`, verified to reach hooks), passes it to the Console over its Host-only local endpoint and exits 0 without printing anything, so a hook can never answer a permission prompt, block or slow Claude, or fail when the Console is off.

## Consequences

- The Console now renders Claude conversations (as a terminal) and sends notifications for them. ADR 0001's "never renders or relays Claude conversations" no longer applies; the rest of 0001 (VS Code Remote-SSH, Termius) stands.
- The terminal is as powerful as Claude: Claude's Bash tool and the `!` prefix run any command. The protection is who can reach the Console (tailnet access rule, device allow-list, WebSocket Origin check), not the terminal. ADR 0003 is amended accordingly.
- The Console edits a file it does not own (`~/.claude/settings.json`). The setup script merges only its own entries, keeps a backup and changes nothing on a second run.
- Status has gaps hooks cannot close: `Stop` does not fire when the owner interrupts, and `SessionEnd` does not fire when `claude` is killed. The Console falls back on the pane's state for its own tmux sessions and on transcript age for sessions it does not own.
- A Console restart leaves the tmux sessions running; the Console adopts them. A Host reboot ends every session; they show as Ended with Resume (`claude --resume <id>`). Nothing resumes on its own. The board is kept in a file so that this holds across the reboot (amended 2026-12-08, issue 22: status was in memory only).
- Console off (ADR 0005) ends the Claude sessions the Console started, never ones started elsewhere.
- Answering a permission prompt from a notification or the board (the `PermissionRequest` hook) is possible and deferred to its own issue, because a hook that decides must fail safe.
