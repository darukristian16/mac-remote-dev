# 07: Services: containers

**What to build:** The Services tab lists Docker containers grouped by Compose project, each with its status shape and word (Running, Unhealthy, Crashed, Stopped), live. The owner restarts, stops (with Undo) and starts a container, restarts a whole group, and restarts a crashed one inline. Crashed means it died without anyone asking it to stop, read from Docker's events, never from the exit code alone.

**Blocked by:** 01

**Status:** done (PR #26; Phone check passed 2026-12-12)

- [x] Containers appear grouped by their Compose project label; statuses update live over SSE
- [x] Status mapping: running (and health `starting`) is Running; failing health check is Unhealthy; a die without a preceding stop or kill, or a restart loop, is Crashed; stopped on request, exited cleanly or created is Stopped
- [x] A container stopped through the Console or `docker stop` that exits 137 or 143 shows Stopped, not Crashed
- [x] Restart, Stop with Undo, Start, Restart all, inline Restart on Crashed rows; failures show the reason inline with a way to the logs
- [x] API-seam tests with a fake `docker` (including its event stream) cover every status and action

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-12):** differs from the text above in two places. Restart all restarts only containers that are up, or one-time jobs would run again (owner approved skipping stopped ones; failed ones are skipped too). A failed action shows Docker's reason; the way to the logs comes with issue 08. An extra status, Exited (n), is for a container that failed while the Console was not watching. Docker keeps under a minute of events on this Host (health checks fill it), so why a container ended is kept in `services.json`. Crashed and Unhealthy notifications (issue 17) are sent.
