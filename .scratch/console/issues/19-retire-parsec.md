# 19: Retire Parsec (needs the owner)

**What to build:** The owner runs the runbook's manual checks and then retires Parsec: the Console is the daily way in, Screen Sharing is the emergency one.

**Blocked by:** 06, 09, 10, 13, 17, 18, 20, 22

**Status:** ready-for-agent

- [ ] Manual checks pass: install and use on the Phone (gestures, Back, push, icon); Host reboot brings back the Console and ended sessions resume; a Claude session is usable on the Phone's Terminal screen; menu bar off and on; setup script run twice changes nothing; the status check in dark, light and simulated deuteranomaly
- [ ] Screen Sharing over Tailscale works from the Laptop as the emergency path
- [ ] Parsec is uninstalled from the Host
- [ ] The prototype is retired: `tailscale serve --https=47643 off` and the `mac-remote-dev-proto` worktree removed

Spec: `.scratch/console/SPEC.md`.
