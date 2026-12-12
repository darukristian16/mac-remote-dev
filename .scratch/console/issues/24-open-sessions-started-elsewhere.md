# 24: Open sessions started elsewhere

**What to build:** A session started outside the Console in tmux (Ghostty or Termius) opens a Terminal screen from its board row, like a Console session. The Console reaches the owner's own tmux server through the `$TMUX` the hook reports and attaches a view session showing only that pane's window, linked into a session of its own (`link-window`; first built grouped with the pane's session, `new-session -t`, which left login shells behind), so the owner's own tmux client is not disturbed. The view shows Claude only: it closes when Claude leaves the pane (`SessionEnd`, the pane gone, or the pane back at a shell), and tmux keys that reach other windows or panes are turned off in it. A session in plain Ghostty (no tmux) cannot be opened: its row says so, with the runbook's way to start it in tmux next time. The runbook adds a `cc` alias for Ghostty: `tmux new -A -s "cc-$(basename "$PWD" | tr .: __)" claude`.

**Blocked by:** 22

**Status:** done (PR #24; Phone check passed 2026-12-12)

- [x] `console hook` also forwards `$TMUX` (socket path); the Console accepts a socket only if it is owned by the owner and is a socket, and matches the pane on that server, never across servers
- [x] Open on an outside row attaches a view session (`cv-<id8>`) on that server whose one window is the pane's, linked to it, and starts no shell; the owner's own tmux sessions and windows are unchanged after
- [x] No bare shell: the view session has no prefix key and no way to another window or pane; it is closed, and the Terminal screen says the session ended, when Claude leaves the pane (`SessionEnd`, pane gone, pane's command no longer `claude`)
- [x] The view session is removed when the Terminal screen closes, the Console restarts or turns off; Console off never ends an outside session (ADR 0005)
- [x] Plain Ghostty sessions (no `$TMUX`) keep their row, with "Started outside tmux" and no Open
- [x] Runbook: the `cc` alias and how a tmux-hosted session shows up
- [x] Amend SPEC ("does not attach a Terminal screen to a pane it does not own") and ADR 0006
- [x] Tests against two real tmux servers on private sockets: open, Claude exits → view closed, foreign or non-socket `$TMUX` refused; Playwright for Open on an outside row

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-08):** owner asked for it after the issue 21 Phone check (outside sessions such as `odoo-dev` were listed but could not be opened). Design open: how the view sizes the window when the owner's Ghostty client is attached too (tmux sizes to the latest client), and whether Esc/⇧Tab from the Phone reach Claude unchanged through the view session.

**Notes (2026-12-12):** built; design in `docs/superpowers/specs/2026-12-12-open-sessions-started-elsewhere-design.md`. It differs from the text above in three places. The view closes when the pane is gone or back at a shell, not on `SessionEnd` (which `/clear` also sends) and not when the command is merely no longer `claude` (a pane running Claude reports its version). The `cc` alias is quoted and replaces `.` and `:`, or folder names with a space or a dot break it (see the runbook). After `/clear` the old row links to the new one and the Phone screen follows; known limit: the Project screen's Past sessions still offers Resume for the conversation from before it. The owner's Phone check passed (runbook section 11).
