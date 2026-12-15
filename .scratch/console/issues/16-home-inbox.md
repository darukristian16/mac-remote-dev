# 16: Home inbox

**What to build:** Home becomes the inbox: Needs-you cards ordered by urgency for a Claude session that needs the owner or failed, a Service that became Crashed or Unhealthy, a Quick command that finished, disk nearly full and Tailscale signed out, each with the one action that resolves it; then Pinned projects, Also running, Recent Quick commands and Earlier. Dismiss, Clear all, the unread badge and "All quiet".

**Blocked by:** 05, 07, 14, 15, 21

**Status:** done (PR #30); Phone check passed 2026-12-16 (owner: "work", with screenshots)

- [x] Each event creates a Home item with its action (session Needs you or Failed: Open; Service: Restart and Logs; Quick command: See output; disk: Open Host health; Tailscale: Details); a Needs-you session item clears itself when the session moves on
- [x] Dismiss and Clear all; unread count on the Home tab
- [x] The remaining sections and the All quiet state
- [x] API-seam tests drive each event through fakes and assert the Home stream

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-16):** design in `docs/superpowers/specs/2026-12-16-home-inbox-design.md`. Quick command cards carry the last line the command printed, not a parsed test summary.
