# 23: Allow or Deny from the Phone

**What to build:** A session that needs permission can be answered from its board row or its notification with Allow or Deny, through the `PermissionRequest` hook, without opening the Terminal screen. The hook must fail safe: if the Console is off, slow or unsure, it returns no decision and the prompt stays in the terminal.

**Blocked by:** 17 (the notification buttons only)

**Status:** board buttons done and checked by hand; notification buttons after 17

- [x] Design the fail-safe: timeout, no answer means no decision, never "allow" by default
- [x] Allow / Deny from the board row
- [x] By hand with real `claude`, for a Console session and a Ghostty session: the buttons appear, Allow and Deny work and the terminal prompt disappears; answering in the terminal first takes the buttons away (Phone, 2026-12-12; the Ghostty answer and terminal-first are the owner's word)
- [ ] Allow / Deny from the notification (after 17)
- [x] Tests for timeout, Console off and a decision arriving after the prompt was answered in the terminal

Spec: `.scratch/console/SPEC.md`. Design: `docs/superpowers/specs/2026-12-10-allow-or-deny-from-the-phone-design.md`.
