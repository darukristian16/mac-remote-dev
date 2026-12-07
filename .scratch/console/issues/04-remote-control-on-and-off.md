# 04: Remote Control on and off

**What to build:** Each Project row has a Remote Control switch, and the Project screen has a Remote Control section with spawn mode (this folder or a new worktree) and "Open in Claude app". Starting runs `claude remote-control` for that Project inside its own tmux window with the owner's interactive shell, so Claude sessions inherit the owner's environment. A failure shows its reason (for example an untrusted folder, or not logged in).

**Blocked by:** 02, 03

**Status:** ready-for-agent

- [ ] Switching on starts Remote Control in a tmux window for the Project with the chosen spawn mode; switching off stops it
- [ ] States starting, running, stopped and failed are shown with the status shapes and words; failure shows the reason from the process output
- [ ] "Open in Claude app" is offered while running
- [ ] Verify first (manual): a Claude session started this way, from the Phone's Claude app, can run `node -v` and `git` in its Bash tool
- [ ] API-seam tests with fake `tmux` and `claude` cover start, stop, immediate exit with a reason, and spawn mode arguments

Spec: `.scratch/console/SPEC.md`.
