# 26: Dragging the terminal's scrollbar stops following the end

**What to build:** On the Laptop, dragging the Terminal screen's scrollbar up leaves the view where it was dragged, as the mouse wheel already does. Today new output pulls the view back to the end during or after the drag.

**Blocked by:** 20

**Status:** needs-design

- [ ] Reproduce on the Laptop and find the cause before fixing (suspected: the drag starts with `pointerdown` on the scrollbar, which does not count as the user scrolling)
- [ ] Dragging up while Claude is writing keeps the view; scrolling back to the end follows again
- [ ] Playwright (desktop project): drag the scrollbar up while output arrives → the view stays

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-08):** seen on the Laptop during the issue 20 Scrollback checks; cause not measured yet.
