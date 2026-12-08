# 25: Start sessions at the Phone's size

**What to build:** A Console session starts at the size of the screen that will show it, not at a fixed 120×40. Today `sessions.go` creates the tmux session with `-x 120 -y 40`; the Terminal screen then attaches at the page's size (issue 20, `terminal.SizeWait`), so Claude draws its first screen at 120 columns and again at the Phone's width, and the Phone's scrollback shows Claude's banner twice.

**Blocked by:** 20

**Status:** needs-design

- [ ] Start a session at the size of the page that asked for it (Start/Resume send the page's `cols`/`rows`, or the start waits for the first attach); fall back to 120×40 when none comes
- [ ] A session started from the Phone shows one banner in its scrollback
- [ ] Tests: real tmux `-L`, start with a size → the pane's `#{pane_width}`/`#{pane_height}` match; Playwright on the phone project: one banner

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-08):** seen in the issue 20 Scrollback Phone checks. Design open: which screen's size wins when the Laptop starts a session and the Phone opens it.
