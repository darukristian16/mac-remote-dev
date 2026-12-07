# 11: Files: browse and view

**What to build:** The Files tab browses every folder under `~` with breadcrumbs and a per-row menu, and opens text files with syntax highlighting. Paths can never escape `~`, even through symlinks. Binary files show size and type only. Empty folders say so.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Breadcrumb navigation through `~`; empty folder state
- [ ] Text files open with syntax highlighting; binary files show size and type
- [ ] Any path resolving outside `~` (including via a symlink) is refused
- [ ] API-seam tests on real temporary folders, including a symlink escape attempt

Spec: `.scratch/console/SPEC.md`.
