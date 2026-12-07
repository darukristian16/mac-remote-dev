# 03: Projects list

**What to build:** The Projects tab lists every git repo directly under `~/dev/projects/` automatically, Pinned first (none yet), with search. The owner can add any folder under `~`, including `~` itself, as a Project, and hide Projects. Added and hidden Projects live in the central Console config, never in a repo.

**Blocked by:** 01

**Status:** ready-for-agent

- [x] Repos under `~/dev/projects/` appear without configuration; a new repo appears after refresh
- [x] Search filters by name; no results shows the empty state
- [x] Adding a folder (including `~`) makes it a Project; hiding removes it from the list; both survive a Console restart
- [x] The central config is written atomically and is never written inside a Project
- [x] API-seam tests cover discovery, add, hide and search against real temporary folders

Spec: `.scratch/console/SPEC.md`.
