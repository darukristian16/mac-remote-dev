# 10: Previews

**What to build:** A Service with a web port gets a Preview switch: on publishes the port over HTTPS on the Host's tailnet name with `tailscale serve` and shows the link; off removes it. Previews stay open until switched off.

**Blocked by:** 06, 07

**Status:** ready-for-agent

- [ ] Switching on creates a `serve` port and shows an open link; switching off removes exactly that port
- [ ] The Console never changes `serve` ports it did not create (such as 47643)
- [ ] Turning the Console off removes its Previews (ADR 0005)
- [ ] API-seam tests with a fake `tailscale` that records `serve` calls

Spec: `.scratch/console/SPEC.md`.
