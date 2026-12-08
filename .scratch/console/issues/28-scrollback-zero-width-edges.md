# 28: Scrollback zero-width characters as xterm counts them

**What to build:** Scrollback's `zeroWidth` (`/[\p{Mn}\p{Me}\p{Cf}]/u` in `web/src/sessions.tsx`) is not the same set as xterm's UnicodeV6 zero-width table. Known differences: C1 control characters, and Hangul jamo U+1160–U+11FF (zero in V6). Make the two agree so a line with them keeps the terminal's columns.

**Blocked by:** 20

**Status:** ready-for-agent

- [ ] Compare `zeroWidth` with xterm's UnicodeV6 table (`@xterm/xterm`) and list every difference
- [ ] Count cells as xterm does for each difference; test lines with a C1 character and with jamo U+1160–U+11FF; mutation-checked

Spec: `.scratch/console/SPEC.md`.
