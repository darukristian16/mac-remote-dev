# 14: Quick commands

**What to build:** The owner declares Quick commands per Project (name, command, optional confirm before running). A tap runs it in the Project's folder in a tmux window with the owner's interactive shell, streaming output live; confirm-before-running ones open a confirmation first. Recent runs are kept with their outcome.

**Blocked by:** 02, 03, 06

**Status:** ready-for-agent

- [ ] Run with live output; exit code decides the outcome wording
- [ ] Confirm-before-running opens a confirmation; cancelling runs nothing
- [ ] One run at a time per Quick command; recent runs are listed with outcome
- [ ] Turning the Console off stops running Quick commands (ADR 0005)
- [ ] API-seam tests with a fake `tmux` and scripted exit codes

Spec: `.scratch/console/SPEC.md`.
