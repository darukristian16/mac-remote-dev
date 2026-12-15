# 08: Service logs

**What to build:** Opening a Service shows its live logs, following the tail as lines arrive, with a jump-to-latest button when the owner has scrolled up.

**Blocked by:** 07

**Status:** done (PR #27; Phone check passed 2026-12-15)

- [x] Logs stream over SSE and follow the tail
- [x] Scrolling up stops following and shows jump-to-latest; tapping it resumes
- [x] API-seam test with a fake `docker logs` stream; Playwright test for follow and jump

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-15):** design in `docs/superpowers/specs/2026-12-15-service-logs-design.md`. Also adds the way to the logs under a failed action (issue 07).
