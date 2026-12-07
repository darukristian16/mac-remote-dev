# 07: Services: containers

**What to build:** The Services tab lists Docker containers grouped by Compose project, each with its status shape and word (Running, Unhealthy, Crashed, Stopped), live. The owner restarts, stops (with Undo) and starts a container, restarts a whole group, and restarts a crashed one inline. Crashed means it died without anyone asking it to stop, read from Docker's events, never from the exit code alone.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Containers appear grouped by their Compose project label; statuses update live over SSE
- [ ] Status mapping: running (and health `starting`) is Running; failing health check is Unhealthy; a die without a preceding stop or kill, or a restart loop, is Crashed; stopped on request, exited cleanly or created is Stopped
- [ ] A container stopped through the Console or `docker stop` that exits 137 or 143 shows Stopped, not Crashed
- [ ] Restart, Stop with Undo, Start, Restart all, inline Restart on Crashed rows; failures show the reason inline with a way to the logs
- [ ] API-seam tests with a fake `docker` (including its event stream) cover every status and action

Spec: `.scratch/console/SPEC.md`.
