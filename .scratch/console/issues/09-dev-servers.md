# 09: Dev servers

**What to build:** The owner declares dev servers per Project (name, command, port) in the central config. The Console runs each in its own tmux window with the owner's interactive shell, shows it under Services and on its Project with the status shapes, and starts, stops and restarts it. Dev servers started by hand are not tracked.

**Blocked by:** 03, 06, 07

**Status:** ready-for-agent

- [ ] Declared dev servers appear under Services and on their Project; start, stop, restart work
- [ ] A dev server that exits on its own shows Crashed
- [ ] Turning the Console off stops its dev server windows (ADR 0005)
- [ ] API-seam tests with a fake `tmux`

Spec: `.scratch/console/SPEC.md`.
