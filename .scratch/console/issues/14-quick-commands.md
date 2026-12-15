# 14: Quick commands

**What to build:** The owner declares Quick commands per Project (name, command, optional confirm before running). A tap runs it in the Project's folder in a tmux window with the owner's interactive shell, streaming output live; confirm-before-running ones open a confirmation first. Recent runs are kept with their outcome.

**Blocked by:** 02, 03, 06

**Status:** built, waiting for the Phone check (branch console/14-quick-commands)

- [x] Run with live output; exit code decides the outcome wording
- [x] Confirm-before-running opens a confirmation; cancelling runs nothing
- [x] One run at a time per Quick command; recent runs are listed with outcome
- [x] Turning the Console off stops running Quick commands (ADR 0005)
- [x] API-seam tests with a fake `tmux` and scripted exit codes

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-15):** design in `docs/superpowers/specs/2026-12-15-quick-commands-design.md`. Quick commands are saved from the page (editor sheet on the Project screen), config version 4. The Quick command finished push (issue 17) is built here.
