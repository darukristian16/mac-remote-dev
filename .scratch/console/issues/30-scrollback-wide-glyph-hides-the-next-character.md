# 30: Scrollback: a wide emoji glyph hides the character after it

**What to build:** On the Phone (2026-12-10, after issue 27) a line `…👍🏽 ❤️]` shows no `]`: the text on the Host has it. Scrollback puts ❤️ in one cell, as xterm's table gives it, but the colour glyph is wider than a cell and paints over the next character. Likely the same on `main` before issue 27 (the old code also gave ❤️ one cell); not checked on the Phone. A glyph must never hide a neighbour.

**Blocked by:** 27

**Status:** done (2026-12-10)

Cause: the terminal counted cells with xterm's old table (most emoji one cell), while tmux, which lays the text out, and the Phone's font give them two. Measured on the Phone: every colour emoji is drawn 2.08 cells wide; tmux 3.8 gives each of them 2. The live terminal had the same overlap, and tmux's redraws came out garbled.

Decided (owner): xterm's graphemes add-on (`@xterm/addon-unicode-graphemes` 0.4.0, experimental) in the Terminal screen, and Scrollback counting with the same rules (`web/src/cellwidth.ts`). Of 61 samples, 58 now agree with tmux (37 before). Not covered: emoji newer than the add-on's table (🫠: one cell, as before), a zero-width space (one cell, as before) and a variation selector on its own (two cells, one before; it does not occur alone in practice). This replaces the widths of issues 27 and 28, and `scripts/gen-cellwidth.mjs`, which generated xterm's old table, goes.

- [x] Measure the glyph widths on the Phone and the live terminal's drawing of the same line
- [x] A rule that shows every character, tested with a line like `[✅ 👨‍👩‍👧 🇯🇵 が 👍🏽 ❤️]` where the `]` must be visible (each emoji has the cells to be drawn in; the test allows 1.5px, and the Phone draws it 0.5px wider than two cells)
- [x] Phone: the line above, `]` visible (in Scrollback; the live terminal was not looked at on the Phone)

Spec: `.scratch/console/SPEC.md`.
