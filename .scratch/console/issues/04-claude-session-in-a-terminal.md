# 04: Claude session in a terminal

**What to build:** The owner starts a Claude session in a Project (its folder or a new git worktree) and uses it on a Terminal screen: the real `claude` CLI in a tmux session of its own (`cs-<id>`), started with the owner's login shell (`exec claude`, so there is never a bare shell), shown with xterm.js over a WebSocket. Several sessions per Project. Ending one asks first. A Console restart adopts running sessions. Replaces the earlier Remote Control version of this issue (ADR 0006): the tmux supervisor, adopt logic and locale fix are reused; Remote Control, its switch and "Open in Claude app" are removed.

**Blocked by:** 02, 03

**Status:** done

- [x] "New session" on the Project screen (and "Start Claude here" in Files later) starts a session in the folder or in a new worktree; the worktree mechanism is verified first (`claude --worktree <name>`, checked 2026-12-07)
- [x] The Terminal screen shows the session live; typing reaches it; the session survives closing the page, a lost connection and a Console restart (adopted)
- [x] End asks for confirmation, then interrupts, sends `/exit` and closes its tmux session if still there
- [x] Console-started sessions get the telemetry-off environment (`DISABLE_TELEMETRY`, `DISABLE_ERROR_REPORTING`, `DISABLE_FEEDBACK_COMMAND`, `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY`) and `LC_CTYPE=UTF-8` when launchd gives no locale
- [x] The WebSocket is served only on `console`, checks the caller, and refuses a foreign Origin
- [x] Remote Control code, API, UI and runbook §9 are removed
- [x] API-seam tests cover start (both modes), a failed start with its reason, adopt, end, a session closed outside the Console, and the WebSocket (both ways, ended, refused for a stranger, a foreign page and an unknown session), against the real tmux on a private socket with a stand-in `claude`; Playwright covers the same flow in the page
- [x] Manual (Phone): in a session started from the Console, Claude runs `node -v` and `git status` in its Bash tool (2026-12-07: v24.19.0, clean tree on console/04-remote-control)

Spec: `.scratch/console/SPEC.md`.
