# Research: Claude Code inside the Console (2026-12-07)

Question: drop Remote Control and the Claude app, run Claude Code inside the Console, with what Claude Code offers (several sessions, progress, status), kept private.

## 1. Privacy facts (Claude Code docs)

- Remote Control: "While Remote Control is connected, the session transcript, including your messages, Claude's responses, and tool activity, is stored on Anthropic servers." Sessions are listed in claude.ai/code and the Claude app. ([remote-control](https://code.claude.com/docs/en/remote-control))
- Plain CLI: prompts and model outputs still go to Anthropic over TLS (that is where the model runs). Consumer retention: 30 days if model-improvement is off, 5 years if on; setting at claude.ai/settings/data-privacy-controls. Local transcripts: `~/.claude/projects/` (plaintext, 30 days, `cleanupPeriodDays`). ([data-usage](https://code.claude.com/docs/en/data-usage))
- Env to cut extra traffic: `DISABLE_TELEMETRY=1`, `DISABLE_ERROR_REPORTING=1`, `DISABLE_FEEDBACK_COMMAND=1`, `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1`; `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` does all of it (and disables Remote Control).
- So: dropping Remote Control removes the server-side transcript copy and the claude.ai listing. It does not stop prompts/code reaching the API.

## 2. Status signals: Claude Code hooks ([hooks](https://code.claude.com/docs/en/hooks))

Every hook gets `session_id`, `transcript_path`, `cwd`, `permission_mode`, `hook_event_name`. Types: `command`, `http` (POSTs the JSON), `mcp_tool`, `prompt`, `agent`.

| Console status | Hook |
|---|---|
| Started / resumed | `SessionStart` (`source`: startup, resume, clear, compact, fork) |
| Working | `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `SubagentStart` |
| Needs you (permission) | `PermissionRequest`; `Notification` `permission_prompt` (after ~6 s) |
| Needs you (question/elicitation) | `Notification` `elicitation_dialog` |
| Done, waiting for next prompt | `Stop` (`last_assistant_message`); `Notification` `idle_prompt` (~60 s) |
| Failed | `StopFailure` (`rate_limit`, `authentication_failed`, `server_error`, …) |
| Ended | `SessionEnd` (`reason`) |
| Mode (plan/auto/…) | `permission_mode` field on every hook |

- `PermissionRequest` can return `allow`/`deny` → approve from the Phone is possible later.
- Unverified: whether `claude --settings <file>` can carry hooks (docs only show `disableAllHooks` there). Alternative: install hooks in `~/.claude/settings.json`, which also covers sessions started in Ghostty.

## 3. Existing tools (what they converge on)

| Tool | Approach | Notes |
|---|---|---|
| CloudCLI / claudecodeui (AGPL) | own chat UI + xterm plugin | lists sessions from `~/.claude/projects`; no push |
| Happy (MIT) | wrapper CLI + native apps + relay | E2E encrypted relay; only sessions started via wrapper |
| Termdeck (commercial) | own UI over session files | board: needs you / working / done; approve/deny from phone; push from machine; view-only when another process drives a session |
| mobux (MIT, Rust) | xterm.js ↔ tmux over WebSocket | key bar (Esc, Tab, ^C, arrows), run vs insert, reader view for scrollback, swipe windows, tmux bell → Web Push |

Own chat UIs lag Claude Code features (slash commands, plan mode, interactive prompts, new releases). A real terminal gets them all.

## 4. Requirements checklist (draft, to agree in brainstorming)

Sessions
- [ ] Start a Claude session in any Project (folder or new worktree); several per Project.
- [ ] Sessions board: every running session with Project, status word + shape (Working / Needs you / Done / Failed), mode, last message, age; "Needs you" first.
- [ ] Sessions started outside the Console (Ghostty) also appear (global hooks).
- [ ] Past sessions per Project from `~/.claude/projects`; Resume (`claude --resume <id>`) into a new window.
- [ ] End a session (with undo-safe confirm per ADR 0003).

Terminal screen
- [ ] Real `claude` in tmux (`console` session), shown via xterm.js over WebSocket; survives Phone disconnects, Console restarts, reattachable from Termius/Ghostty.
- [ ] Phone key bar: Esc, Tab, Shift+Tab (mode cycle), Ctrl+C, arrows, Enter, `/`, `@`.
- [ ] Native composer field (avoids mobile IME bugs), dictation works; send vs insert.
- [ ] Scrollback that is readable on the Phone (reader view or tmux copy mode).
- [ ] Resize handling between Phone, Laptop and Ghostty clients.
- [ ] Attach files/images: upload to the Host and insert the path.

Notifications
- [ ] Web Push on Needs you, Done, Failed, with a deep link to the session (issue 17 scope).
- [ ] Optional later: Allow/Deny from the notification or board via `PermissionRequest`.

Privacy & security
- [ ] No Remote Control; set the telemetry-off env for Console-started sessions.
- [ ] Terminal WebSocket only through tsnet + device allowlist; Origin check; no listener outside tsnet except a local hook endpoint (Unix socket or 127.0.0.1).
- [ ] Hook endpoint accepts only local callers; hook failure never blocks Claude (short timeout, `async`).
- [ ] Runbook step: training opt-out in claude.ai privacy settings.

Docs
- [ ] Replace ADR 0001; amend ADR 0003 (a terminal can do anything); update SPEC, GLOSSARY, issues 04–19.
