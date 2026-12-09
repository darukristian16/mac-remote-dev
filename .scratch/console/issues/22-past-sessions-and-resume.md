# 22: Past sessions and Resume

**What to build:** A Project screen lists its past Claude sessions from `~/.claude/projects/` (date, first prompt), and any Ended session (after a reboot, or one that was quit) has Resume, which starts `claude --resume <id>` in a tmux session of its own (ADR 0006), in the folder the session ran in. Nothing resumes on its own.

**Blocked by:** 21

**Status:** done (PR #9; Phone and reboot checks passed 2026-12-08)

- [x] Past sessions per Project, newest first, read only from the transcripts
- [x] Resume opens a tmux session of its own with the same conversation, and its Terminal screen
- [x] After a Host reboot, sessions the Console knew show as Ended with Resume (manual)
- [x] API-seam tests on a temporary `~/.claude/projects/` with recorded transcripts

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-08):** checked against claude 2.1.339 in a scratch repo: `--resume <id>` keeps the id and appends to the same transcript; from another folder it finds the conversation but runs there (so the Console resumes in the transcript's `cwd`); an unknown id exits 1 at once with "No conversation found with session ID: …". The board is kept in `sessions.json` next to the config; sessions heard of before `kern.boottime` are Ended. Owner chose: newest 10 past sessions with Show all (N); dates "Today, 09:37" / "7 Dec, 21:10".

**Notes (2026-12-09):** the "This session has ended" screen also has Resume (PR #14), the same action as the board's; Phone-checked. A session ended before its first message has no transcript, so its Resume says so.
