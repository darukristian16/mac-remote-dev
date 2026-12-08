# 27: Scrollback spacing for emoji sequences

**What to build:** Scrollback (issue 20) puts each character in the terminal's own cells (`cellSpacing` in `web/src/sessions.tsx`). Sequences with a variation selector (U+FE0F) or a zero-width joiner (U+200D) have not been checked: their cell count and spacing should match what xterm shows for the same line.

**Blocked by:** 20

**Status:** ready-for-agent

- [ ] Measure xterm (UnicodeV6, the Console's setting) for `❤️`, `👍🏽`, `👨‍👩‍👧` and a line of them with text after; Scrollback lines up with the terminal's columns for each
- [ ] Unit or Playwright test with those lines; mutation-checked

Spec: `.scratch/console/SPEC.md`.
