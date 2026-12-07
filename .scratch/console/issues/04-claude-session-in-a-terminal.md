# 04: Claude session in a terminal

**What to build:** The owner starts a Claude session in a Project (its folder or a new git worktree) and uses it on a Terminal screen: the real `claude` CLI in a `cs-<id>` window of the Console's tmux session, started with the owner's login shell (`exec claude`, so there is never a bare shell), shown with xterm.js over a WebSocket. Several sessions per Project. Ending one asks first. A Console restart adopts running windows. Replaces the earlier Remote Control version of this issue (ADR 0006): the tmux supervisor, adopt logic and locale fix are reused; Remote Control, its switch and "Open in Claude app" are removed.

**Blocked by:** 02, 03

**Status:** in-progress

- [ ] "New session" on the Project screen (and "Start Claude here" in Files later) starts a session in the folder or in a new worktree; the worktree mechanism (a `claude` flag or `git worktree add`) is verified first
- [ ] The Terminal screen shows the session live; typing reaches it; the window survives closing the page, a lost connection and a Console restart (adopted)
- [ ] End asks for confirmation, then interrupts, sends `/exit` and removes the window if still there
- [ ] Console-started sessions get the telemetry-off environment (`DISABLE_TELEMETRY`, `DISABLE_ERROR_REPORTING`, `DISABLE_FEEDBACK_COMMAND`, `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY`) and `LC_CTYPE=UTF-8` when launchd gives no locale
- [ ] The WebSocket is served only on `console`, checks the caller, and refuses a foreign Origin
- [ ] Remote Control code, API, UI and runbook §9 are removed
- [ ] API-seam tests with fake `tmux`/`claude` cover start (both spawn modes), adopt, end; WebSocket test against a real tmux window with a stand-in program
- [ ] Manual (Phone): in a session started from the Console, Claude runs `node -v` and `git status` in its Bash tool

Spec: `.scratch/console/SPEC.md`.
