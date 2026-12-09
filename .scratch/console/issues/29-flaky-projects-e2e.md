# 29: Two flaky tests

**What to build:** Two tests failed at random, on `main` too (seen 2026-12-08 at `7d149c7`). Each had a real cause, found and fixed here.

**Blocked by:** —

**Status:** done (2026-12-09)

- [x] `web/e2e/projects.spec.ts` "adding a folder, ~ included, and hiding survive a Console restart…" failed about 4 runs in 10 (`~/missing does not exist.` never appeared). Cause, from a timeline of the field: a sheet is mounted open with its state already new, and its `useEffect(() => { if (open) reset }, [open])` ran after the next frame; text typed before that frame was wiped (the field read `~/missing`, then `~/`, and Add sent `~/`, which added the home folder). A busy page's frame is late, so a person typing at once could hit it too. The three sheets (Add a folder, New session, End session) now reset with `useResetOnReopen` (`web/src/ui/Sheet.tsx`), which runs only when a sheet that stayed mounted opens again, never at mount.
- [x] `TestASessionClearedInPlaceIsNotResumable` failed about 2 runs in 13. Cause: the Console learned a session's tmux pane and socket only on its next poll, which skips a session while it starts; a hook event that came right after the start (Claude changes its id on `/clear`) matched no pane and made a second, outside row. `start` now reads the pane and socket from tmux itself and records them.
- [x] Tests that fail every time without the fix: with the frame delayed 400 ms (Add sheet) or 1.5 s (New session sheet), typing or choosing at once is kept, and a closed and reopened sheet starts clean; with the poll set to an hour, the cleared session is matched by its pane. Mutation-checked.

Spec: `.scratch/console/SPEC.md`.
