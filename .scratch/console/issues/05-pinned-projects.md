# 05: Pinned projects

**What to build:** The owner pins a Project to keep its Remote Control running: it starts when the Console starts, is restarted with backoff if it exits, and comes back after a Host reboot. Pinned projects list first. This completes the first slice: the owner can use it from the Phone.

**Blocked by:** 04

**Status:** ready-for-agent

- [ ] Pin and Unpin from the row and the Project screen; Pinned projects list first
- [ ] A Pinned project's Remote Control starts with the Console and is restarted with increasing delays when it exits; an unpinned one is not restarted
- [ ] API-seam tests with a fake `claude` that exits cover restart, backoff and unpin stopping restarts
- [ ] Manual: reboot the Host; the Console and Pinned projects' Remote Control return, and their sessions are reachable from the Phone's Claude app

Spec: `.scratch/console/SPEC.md`.
