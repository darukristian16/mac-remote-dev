# 17: Push notifications and install

**What to build:** The Console can be installed on the Phone as an app (manifest, maskable and plain icons, service worker), and sends Web Push for seven events, each opening the matching screen: a Claude session needs the owner, is Done or Failed, plus the four Home events.

**Blocked by:** 16

**Status:** first part done (install, and push for Claude sessions; PR #25, Phone check passed 2026-12-12); the other four events after 07, 14, 15 and 16

- [x] Install on the Phone shows the pilot-light icon and opens full screen (manual)
- [ ] Push for: Claude session Needs you, Done, Failed (one tag per session, so a newer one replaces the older; tapping opens the Terminal screen); Service Crashed or Unhealthy, Quick command finished, disk nearly full, Tailscale signed out; tapping opens the matching screen
- [x] Push keys are generated on first start and kept with the config
- [ ] API-seam test asserts a push is sent per event (fake push endpoint); manual check on the Phone

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-12):** built ahead of 16, which the three Claude session events do not need; design in `docs/superpowers/specs/2026-12-12-push-and-install-design.md`. The boxes still open wait for the other events. New events call `push.Service.Send` as `server.Notices` does. Allow and Deny on a notification (issue 23) are not built.

**Notes (2026-12-15):** disk nearly full and Tailscale signed out are built (issue 15, PR #28) with API-seam tests; not yet checked as notifications on the Phone. Quick command finished waits for 14; the box stays open.

**Notes (2026-12-15, issue 14):** Quick command finished is pushed (tag per command, opens the run); API-seam tested, not yet checked on the Phone.

**Notes (2026-12-16, issue 16):** the same events are Home items (inbox on the Host); the 'same events become Home items' part of the SPEC is done.
