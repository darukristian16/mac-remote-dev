# 26: Dragging the page's scrollbar stops Scrollback following the end

**What to build:** On a computer, dragging the page's scrollbar up on the Scrollback screen leaves the view where it was dragged, as the mouse wheel already does.

**Blocked by:** 20

**Status:** done (2026-12-10)

Cause (reproduced, with the fonts delayed): it was never the Terminal screen. The Terminal's xterm runs in tmux's alternate screen (`TERM=xterm-256color`), so it has no scrollback and no scrollbar to drag. The Scrollback screen opens at the newest line and scrolls there again when its text arrives and when the cells are evened (after the fonts load); it stopped following only on `touchstart`, `wheel` or `keydown`, and a drag of the page's scrollbar fires none of those, only `pointerdown` and `mousedown`. A drag made before the fonts arrived was undone (7093 → 6433 → 7093 px). `pointerdown` now counts as having moved.

- [x] Reproduced and the cause found before fixing
- [x] Dragging up while the fonts load keeps the view (test in the new `desktop` Playwright project: Desktop Chrome with the page's scrollbar shown; mutation-checked)
- [x] Scrolling back to the end: nothing follows the end after the first load (the page is a snapshot), so there is nothing to resume

Spec: `.scratch/console/SPEC.md`.
