# 17: Push notifications and install

**What to build:** The Console can be installed on the Phone as an app (manifest, maskable and plain icons, service worker), and sends Web Push for seven events, each opening the matching screen: a Claude session needs the owner, is Done or Failed, plus the four Home events.

**Blocked by:** 16

**Status:** ready-for-agent

- [ ] Install on the Phone shows the pilot-light icon and opens full screen (manual)
- [ ] Push for: Claude session Needs you, Done, Failed (one tag per session, so a newer one replaces the older; tapping opens the Terminal screen); Service Crashed or Unhealthy, Quick command finished, disk nearly full, Tailscale signed out; tapping opens the matching screen
- [ ] Push keys are generated on first start and kept with the config
- [ ] API-seam test asserts a push is sent per event (fake push endpoint); manual check on the Phone

Spec: `.scratch/console/SPEC.md`.
