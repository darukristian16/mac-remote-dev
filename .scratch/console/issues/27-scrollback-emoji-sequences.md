# 27: Scrollback spacing for emoji sequences

**What to build:** Scrollback (issue 20) puts each character in the terminal's own cells. Emoji with a variation selector (U+FE0F), a skin tone, a zero-width joiner or a flag's two halves took the wrong number of cells: the browser draws such a cluster as one glyph and spaced it once.

**Blocked by:** 20

**Status:** done (2026-12-09, with 28; Phone check not needed: a layout the e2e measures)

What xterm gives (its Unicode "6", counted by code point, read back from xterm itself with the bytes tmux sends): ❤️ 1, 👍🏽 2, 👨‍👩‍👧 3, 🇯🇵 2, 👩‍❤️‍👨 3, 1️⃣ 1, が 2, `e`+accent 1. The live terminal's own DOM drawing of these clusters is not on that grid (the browser draws a joined emoji as one glyph); Scrollback follows the grid, which is what keeps the text after them in its column.

- [x] Measure xterm for each (done: `@xterm/headless` fed tmux's real output) and put each cluster in exactly those cells: clusters (`Intl.Segmenter`) are counted by their code points' cells and spaced as one
- [x] Playwright test with those lines, a marker after each, checked against xterm's cells; mutation-checked

Superseded widths (issue 30, 2026-12-10): the terminal now counts as tmux does (an emoji is two cells), so the numbers above are history.

Spec: `.scratch/console/SPEC.md`.
