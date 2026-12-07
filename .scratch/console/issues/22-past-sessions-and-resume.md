# 22: Past sessions and Resume

**What to build:** A Project screen lists its past Claude sessions from `~/.claude/projects/` (date, first prompt), and any Ended session (after a reboot, or one that was quit) has Resume, which starts `claude --resume <id>` in a new window. Nothing resumes on its own.

**Blocked by:** 21

**Status:** ready-for-agent

- [ ] Past sessions per Project, newest first, read only from the transcripts
- [ ] Resume opens a new window with the same conversation and its Terminal screen
- [ ] After a Host reboot, sessions the Console knew show as Ended with Resume (manual)
- [ ] API-seam tests on a temporary `~/.claude/projects/` with recorded transcripts

Spec: `.scratch/console/SPEC.md`.
