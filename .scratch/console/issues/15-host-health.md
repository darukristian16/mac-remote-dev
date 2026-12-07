# 15: Host health

**What to build:** Home's header shows the Host pill with the pilot light, opening a Host health screen with disk, CPU, memory, uptime, Tailscale state and logged-in state.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Host health screen shows all six values, live
- [ ] The Host pill reflects Host OK or a warning (for example disk nearly full) with the status shapes and words
- [ ] API-seam tests with a fake `tailscale status` and injectable system readings

Spec: `.scratch/console/SPEC.md`.
