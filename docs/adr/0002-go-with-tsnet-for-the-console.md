# Go with tsnet for the Console

The Console's Host service is written in Go and joins the tailnet through tsnet as its own device, `console`, rather than listening on a Host port behind `tailscale serve`. tsnet gives us, for free, the three things the Console would otherwise have to build: binding only to the tailnet, HTTPS certificates, and knowing which device (Laptop or Phone) sent each request. That also makes the access rule a single line: only the Laptop and Phone may reach `console`.

## Considered Options

- **TypeScript on Node**: one language front and back, but it needs a mise-managed runtime under launchd and has no tsnet, so it would use the `tailscale` CLI and add its own access checks.
- **Rust**: viable, but the Console is glue work (processes, Docker, git, files) that gains nothing from Rust's speed, while every change costs more, and there is no official tsnet for Rust.

## Consequences

- The Console is a second tailnet device alongside the Host. Previews are still published by `tailscale serve` on the Host itself, not through the `console` device.
- Losing tsnet (or moving off Tailscale) would mean rebuilding authentication and TLS, so this is the hardest decision here to undo.
