# 16: Home inbox

**What to build:** Home becomes the inbox: Needs-you cards ordered by urgency for a Service that became Crashed or Unhealthy, a Quick command that finished, disk nearly full and Tailscale signed out, each with the one action that resolves it; then Pinned projects, Also running, Recent Quick commands and Earlier. Dismiss, Clear all, the unread badge and "All quiet".

**Blocked by:** 05, 07, 14, 15

**Status:** ready-for-agent

- [ ] Each of the four events creates a Home item with its action (Restart and Logs; See output; Open Host health; Details)
- [ ] Dismiss and Clear all; unread count on the Home tab
- [ ] The remaining sections and the All quiet state
- [ ] API-seam tests drive each event through fakes and assert the Home stream

Spec: `.scratch/console/SPEC.md`.
