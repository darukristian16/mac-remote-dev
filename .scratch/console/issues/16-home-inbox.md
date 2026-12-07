# 16: Home inbox

**What to build:** Home becomes the inbox: Needs-you cards ordered by urgency for a Claude session that needs the owner or failed, a Service that became Crashed or Unhealthy, a Quick command that finished, disk nearly full and Tailscale signed out, each with the one action that resolves it; then Pinned projects, Also running, Recent Quick commands and Earlier. Dismiss, Clear all, the unread badge and "All quiet".

**Blocked by:** 05, 07, 14, 15, 21

**Status:** ready-for-agent

- [ ] Each event creates a Home item with its action (session Needs you or Failed: Open; Service: Restart and Logs; Quick command: See output; disk: Open Host health; Tailscale: Details); a Needs-you session item clears itself when the session moves on
- [ ] Dismiss and Clear all; unread count on the Home tab
- [ ] The remaining sections and the All quiet state
- [ ] API-seam tests drive each event through fakes and assert the Home stream

Spec: `.scratch/console/SPEC.md`.
