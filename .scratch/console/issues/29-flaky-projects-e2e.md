# 29: Flaky e2e: adding a folder, ~ included, and hiding survive a restart

**What to build:** `web/e2e/projects.spec.ts` "adding a folder, ~ included, and hiding survive a Console restart; a hidden Project can be shown again" fails about 3 in 5 with `--repeat-each 5`, on `main` as well (seen 2026-12-08 at `7d149c7`): `expect(locator).toHaveText("~/missing does not exist.")` times out. Find the cause and make the test reliable without weakening what it checks.

**Blocked by:** —

**Status:** needs-triage

- [ ] Reproduce with `npx playwright test e2e/projects.spec.ts --repeat-each 5`; capture the trace of a failing run
- [ ] Find whether the page or the test is at fault (a race between the add request and the error shown, or a locator that matches a stale element)
- [ ] Fix; 20 repeats pass

Spec: `.scratch/console/SPEC.md`.
