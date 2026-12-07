# 23: Allow or Deny from the Phone (later)

**What to build:** A session that needs permission can be answered from its board row or its notification with Allow or Deny, through the `PermissionRequest` hook, without opening the Terminal screen. The hook must fail safe: if the Console is off, slow or unsure, it returns no decision and the prompt stays in the terminal.

**Blocked by:** 17, 21

**Status:** needs-design

- [ ] Design the fail-safe: timeout, no answer means no decision, never "allow" by default
- [ ] Allow / Deny from the board row and the notification; the terminal prompt disappears
- [ ] Tests for timeout, Console off and a decision arriving after the prompt was answered in the terminal

Spec: `.scratch/console/SPEC.md`.
