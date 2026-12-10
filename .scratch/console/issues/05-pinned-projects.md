# 05: Pinned projects

**What to build:** The owner pins a Project to keep it at hand: Pinned projects list first on Projects and appear on Home. Pinning starts nothing and keeps nothing running (ADR 0006: sessions never resume on their own).

**Blocked by:** 03

**Status:** done (PR #19; Phone check passed 2026-12-10)

- [x] Pin and Unpin from the row and the Project screen; Pinned projects list first (their own section; the rest is "Other projects")
- [x] Pins are kept in the config (`projects.pinned`, config version 3, so an older Console refuses the file rather than dropping them) and survive a restart
- [x] API-seam tests for pin, unpin and ordering (`POST /api/projects/pin`, `/unpin`)

Spec: `.scratch/console/SPEC.md`.
- [x] Phone (runbook): pin and unpin from a row and from the Project screen (2026-12-10)

**Notes (2026-12-10):** Pinned projects on Home come with Home itself (issue 16); Home is still a placeholder.
