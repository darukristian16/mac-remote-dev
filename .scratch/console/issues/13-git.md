# 13: git

**What to build:** A Project's screen shows git status and diff, and lets the owner commit (all changes, with a message) and push after a confirmation. No reset, force-push or branch delete.

**Blocked by:** 03, 11

**Status:** ready-for-agent

- [ ] Status and per-file diff on the Project screen
- [ ] Commit with a message; push only after a confirmation, with the failure reason shown if it fails
- [ ] No destructive git operation is offered or accepted by the API
- [ ] API-seam tests against real temporary repos with a local bare remote

Spec: `.scratch/console/SPEC.md`.
