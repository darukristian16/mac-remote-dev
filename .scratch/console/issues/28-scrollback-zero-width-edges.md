# 28: Scrollback zero-width characters as xterm counts them

**What to build:** Scrollback's zero-width set (`/[\p{Mn}\p{Me}\p{Cf}]/u`, the current Unicode data) was not xterm's: it counts 197 code points as no cell that we counted as one (C1 controls U+007F–009F, Hangul jamo U+1160–11FF, U+1734, U+302E–302F), and 1,219 as a cell that we counted as none (the soft hyphen, Arabic signs, marks added to Unicode after xterm's table). Wide characters already agreed, in every code point.

**Blocked by:** 20

**Status:** done (2026-12-09, with 27)

- [x] Compare with xterm's table and list every difference (above, from `@xterm/headless` 6.0.0)
- [x] `web/src/cellwidth.ts`, generated from xterm by `scripts/gen-cellwidth.mjs` (`--check` says whether it is current), replaces the hand-written wide and zero-width tests; a test checks 54 code points against xterm's own values, including the edges of its ranges
- [x] A cluster that takes no cell (a control, a filler) is drawn as nothing, as xterm draws it; a mark xterm does not know takes a cell of its own, as xterm gives it
- Known limit: a character the browser draws with no width whatever the spacing (the soft hyphen, which xterm draws as a blank cell) and the Arabic number signs U+0600–0605 (drawn several cells wide) keep their natural width. Seen in no Claude output so far.

Superseded (issue 30, 2026-12-10): `cellwidth.ts` is no longer generated from xterm's old table; it uses the rules of the graphemes add-on, and the generator script is gone.

Spec: `.scratch/console/SPEC.md`.
