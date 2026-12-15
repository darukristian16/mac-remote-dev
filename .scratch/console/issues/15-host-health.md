# 15: Host health

**What to build:** Home's header shows the Host pill with the pilot light, opening a Host health screen with disk, CPU, memory, uptime, Tailscale state and logged-in state.

**Blocked by:** 01

**Status:** done (PR #28); Phone check passed 2026-12-15 except the Tailscale rows after the `TERM=dumb` fix, not seen

- [x] Host health screen shows all six values, live
- [x] The Host pill reflects Host OK or a warning (for example disk nearly full) with the status shapes and words
- [x] API-seam tests with a fake `tailscale status` and injectable system readings

Spec: `.scratch/console/SPEC.md`.

**Notes (2026-12-15):** the disk warns above 85% used and tells once, re-arming at 80% or below; neither push fires for a state already there when the Console starts. "Logged in" is the Host's Tailscale login (`NeedsLogin` is signed out). The pill shows signed out before a full disk. New fakeable programs: `df`, `top`, `sysctl`. Not fixed: uptime does not tick while the screen sits open; a failing `tailscale` shows Unknown with no warning.
