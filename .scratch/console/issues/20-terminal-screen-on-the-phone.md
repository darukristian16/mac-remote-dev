# 20: Terminal screen on the Phone

**What to build:** The Terminal screen becomes comfortable on the Phone: a key bar (owner's choice 2026-12-07: Esc, Tab, Shift+Tab, ↑, ↓, Ctrl+C, Enter, 48px each; ← → dropped, the composer edits text), a native composer field with Send and Insert (dictation works; avoids xterm.js composition bugs on mobile keyboards), a reader view of the pane's scrollback, and sending a file or photo to the Host with its path inserted.

**Blocked by:** 04

**Status:** done (PRs #11–#13; Phone checks passed 2026-12-08 and 2026-12-09; runbook §10)

- [x] Key bar sends the right sequences (arrows follow the cursor-key mode); keys never take focus, so the keyboard stays open; the tab bar steps aside while typing and the terminal stays above the bar
- [x] Manual (Phone, 2026-12-07): ↓ ⏎ answered Claude's menu; the composer sent a prompt; Claude's prompt stayed visible above the bar
- [x] Manual (Phone): Shift+Tab cycles Claude's mode (2026-12-08)
- [x] Composer: Send types the text, then Enter; Insert types it without Enter
- [x] Manual (Phone): dictation into the composer works (2026-12-08)
- [x] Reader view shows the pane's history, readable and searchable on the Phone (Scrollback, PR #12; Phone 2026-12-08)
- [x] Upload lands in a Console-owned folder on the Host and inserts its path (Phone 2026-12-09: gallery screenshot and camera photo, Claude read both unprompted)
- [x] Playwright tests for key bar and composer against a stand-in program

Spec: `.scratch/console/SPEC.md`.
