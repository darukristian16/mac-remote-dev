# 20: Terminal screen on the Phone

**What to build:** The Terminal screen becomes comfortable on the Phone: a key bar (Esc, Tab, Shift+Tab, Ctrl+C, arrows, Enter, `/`, `@`), a native composer field with Send and Insert (dictation works; avoids xterm.js composition bugs on mobile keyboards), a reader view of the pane's scrollback, and sending a file or photo to the Host with its path inserted.

**Blocked by:** 04

**Status:** ready-for-agent

- [ ] Key bar sends the right sequences; Shift+Tab cycles Claude's mode
- [ ] Composer: Send types the text and Enter; Insert types it only; dictation via the Phone keyboard works
- [ ] Reader view shows the pane's history, readable and searchable on the Phone
- [ ] Upload lands in a Console-owned folder on the Host and inserts its path
- [ ] Playwright tests for key bar and composer against a stand-in program; manual check on the Phone

Spec: `.scratch/console/SPEC.md`.
