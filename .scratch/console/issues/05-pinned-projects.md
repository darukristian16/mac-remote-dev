# 05: Pinned projects

**What to build:** The owner pins a Project to keep it at hand: Pinned projects list first on Projects and appear on Home. Pinning starts nothing and keeps nothing running (ADR 0006: sessions never resume on their own).

**Blocked by:** 03

**Status:** ready-for-agent

- [ ] Pin and Unpin from the row and the Project screen; Pinned projects list first
- [ ] Pins are kept in the config and survive a Console restart
- [ ] API-seam tests for pin, unpin and ordering

Spec: `.scratch/console/SPEC.md`.
