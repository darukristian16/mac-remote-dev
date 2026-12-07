# 18: Gestures

**What to build:** Gestures are added on top of the existing taps: swipe a row left for its two actions (Projects: Pin, Claude; Services: Logs, Restart; Files: Rename, Trash), pull to refresh on the four root screens, drag a sheet down to close it. Every gesture keeps its tap equivalent, and motion respects reduce-motion.

**Blocked by:** 05, 08, 12

**Status:** ready-for-agent

- [ ] Swipe actions on Projects, Services and Files rows, each also reachable by tap
- [ ] Pull to refresh on Home, Projects, Services, Files
- [ ] Drag-down closes sheets
- [ ] Under reduce-motion there are no slides, scaling, status pulses or shimmer
- [ ] Playwright tests for each gesture and its tap equivalent; manual check on the Phone

Spec: `.scratch/console/SPEC.md`.
