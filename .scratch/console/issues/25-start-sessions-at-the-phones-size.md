# 25: Start sessions at the Phone's size

**What to build:** A Console session starts at the size of the screen that will show it, not at a fixed 120×40. Before, `sessions.go` created the tmux session with `-x 120 -y 40`; the Terminal screen then attached at the page's size (issue 20, `terminal.SizeWait`), so Claude drew its first screen at 120 columns and again at the Phone's width, and the Phone's scrollback showed Claude's banner twice.

**Blocked by:** 20

**Status:** done (PR #15; Phone check passed 2026-12-09)

Decision (owner, 2026-12-09): each device remembers the Terminal size it last saw (`localStorage` `console.term-size`, `web/src/termsize.ts`) and sends it with Start and Resume (`cols`, `rows`). The very first start on a device still uses 120×40, so it shows the double banner once. The short terminal above an open keyboard (`body.kb-open`) is not remembered.

- [x] `POST /api/sessions` and `/api/sessions/resume` take optional `cols`/`rows`; the tmux session starts at them; none, or outside 20–500 × 5–200, starts at 120×40 and never refuses the start
- [x] The Terminal screen keeps the size it sends, and Start and Resume send the kept one
- [x] Tests: real tmux, the stand-in's `stty size` is the sent size and attaching at it changes nothing; the fallbacks; Resume; Playwright: nothing sent before a Terminal has been seen, then the kept size on Start and Resume, and no keyboard size kept
- [x] Phone (runbook): a session started after one Terminal screen has been seen shows one banner in Scrollback (new and resumed, 2026-12-09)

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-08):** seen in the issue 20 Scrollback Phone checks. Not done, by choice: measuring the Terminal's size before it is shown, and clearing tmux's history after attach (tmux keeps reflowed copies).
