# 21: Sessions board and status hooks

**What to build:** A Sessions tab lists every Claude session on the Host, grouped by Session status (Needs you first, then Working, Done, Failed; Ended under them), each with Project, mode, what it is doing or its last message, and age, live over SSE. Status comes from Claude Code hooks: the setup script merges `command` hooks running `console hook` into `~/.claude/settings.json` (backup first, idempotent, owner asked before the first run), so sessions started in Ghostty or Termius appear too. Project rows show their session count and whether one needs the owner.

**Blocked by:** 04

**Status:** done (checked on the Phone 2026-12-08; runbook §11)

- [x] Verify first: a `command` hook inherits `$TMUX_PANE`; `async` hooks with a short timeout never delay Claude
- [x] `console hook` forwards the event plus `$TMUX_PANE` over the Host-only local endpoint, prints nothing and exits 0 always (Console off, bad input, `PermissionRequest`)
- [x] Event → status mapping as in the spec; fallbacks for interrupt (no `Stop`) and kill (no `SessionEnd`) using pane state and transcript age
- [x] Setup merges only the Console's entries, keeps a backup, a second run changes nothing, and an uninstall path removes them
- [x] Sessions tab (fifth tab) with status shapes and words; Ghostty sessions show but open no Terminal screen
- [x] API-seam tests feed recorded hook events through `console hook`; Playwright test for the board

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-07):** checked against claude 2.1.337 with a capture hook: `$TMUX_PANE` is inherited; an `async` hook that ran 12 s did not delay a turn (its `timeout` is not enforced, so `console hook` stops itself after 1 s); Esc and `kill -9` fire no event. The interrupt fallback reads the transcript's last entry instead of the screen (owner agreed); status is kept in memory until issue 22. Not in 21 (owner): the board's New session bottom bar.

**Notes (2026-12-08):** Phone check passed. The setup rerun found that the hooks step rewrote the file every run (Claude Code reorders keys when it saves settings.json); fixed so a Console hook with the right content is left as it is.
