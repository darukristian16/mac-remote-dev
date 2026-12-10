# 30: Scrollback: a wide emoji glyph hides the character after it

**What to build:** On the Phone (2026-12-10, after issue 27) a line `…👍🏽 ❤️]` shows no `]`: the text on the Host has it. Scrollback puts ❤️ in one cell, as xterm's table gives it, but the colour glyph is wider than a cell and paints over the next character. Likely the same on `main` before issue 27 (the old code also gave ❤️ one cell); not checked on the Phone. A glyph must never hide a neighbour.

**Blocked by:** 27

**Status:** needs-design

Open: how much room a glyph wider than its cells takes. Giving it the cells its own width needs (rounded up) keeps every character visible but moves the rest of the line off xterm's grid by a cell; the live terminal itself draws ❤️ two cells wide in the browser (measured) though its grid says one. Measure the Phone's emoji font (Noto Color Emoji) for ✅ ❤️ 👍 👍🏽 🇯🇵 👨‍👩‍👧 before choosing a rule.

- [ ] Measure the glyph widths on the Phone and the live terminal's drawing of the same line
- [ ] A rule that shows every character, tested with a line like `[✅ 👨‍👩‍👧 🇯🇵 が 👍🏽 ❤️]` where the `]` must be visible (no glyph overlaps the next character's box)
- [ ] Phone: the line above, `]` visible

Spec: `.scratch/console/SPEC.md`.
