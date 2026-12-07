# Mac Remote Dev

Turning an always-on Mac mini (the **Host**) into the one place where development happens, reached from a Windows **Laptop** and an Android **Phone** over [Tailscale](https://tailscale.com), without streaming a remote desktop.

Part of the job is done by tools that already exist: VS Code Remote-SSH on the Laptop, and Termius with mosh and tmux on the Phone. The one piece built here is the **Console**: a small Go executable on the Host that joins the tailnet as its own device and serves a phone-first web app that runs Claude Code sessions in a terminal (no Remote Control, so no copy of the transcript is kept for claude.ai) with a board of every session's status, and manages Projects, Services, files, git, Quick commands and Host health.

Status: early. The first slice is the bare Console: the app shell, the access check and the test seams. See `.scratch/console/issues/` for the plan.

## Read first

- `GLOSSARY.md`: the words used everywhere (Host, Project, Service, Preview, …)
- `docs/adr/`: the decisions and why
- `docs/design/DESIGN.md`: how the Console looks and moves
- `.scratch/console/SPEC.md`: the Console v1 spec

## Build

Tools come from `mise.toml` (Go and Node):

```sh
mise install
make            # builds the page (web/) and embeds it in bin/console
make test       # go vet, Go tests, TypeScript typecheck
make e2e        # Playwright against the built executable, with fake Host programs
```

## Run

On the Host, one re-runnable script installs what the Host needs and starts the Console at every login as a launchd agent, joined to your tailnet as the device `console`:

```sh
scripts/setup-host.sh --allow my-laptop,my-phone
```

`--allow` lists the tailnet machine names that may use the Console; every other device gets 403. Then open `https://console.<your-tailnet>.ts.net`. The steps a script cannot do (the node's first login, key expiry, the Tailscale access rule, HTTPS certificates, the Phone and Laptop) are in [`docs/runbook.md`](docs/runbook.md).

For development, a loopback-only mode skips Tailscale and runs every external program from a folder of fakes:

```sh
make dev                    # Console on http://127.0.0.1:47700
cd web && npm run dev       # live-reloading page that proxies the API to it
```

## Layout

| Path | What |
|---|---|
| `cmd/console` | the executable (tsnet or loopback dev mode) |
| `internal/server` | HTTP handler: JSON API, server-sent events, the embedded page |
| `internal/caller` | which device sent a request, and the allow-list |
| `internal/hostprog` | the one seam to the Host's programs (docker, tmux, claude, launchctl, tailscale, git) |
| `internal/testkit`, `cmd/fakeprog` | in-process test harness and fake programs that record arguments and play scripts |
| `web/` | the TypeScript single-page app (Preact, Vite) and its Playwright tests |
| `scripts/setup-host.sh`, `docs/runbook.md` | preparing the Host: the setup script and the manual steps |

## Licence

MIT, see `LICENSE`. The bundled IBM Plex fonts and the Noto Sans Symbols 2 subset are under the SIL Open Font License 1.1, the Lucide icons under the ISC License and xterm.js under the MIT License; the texts ship in `web/public/licenses/` and are served by the Console at `/licenses/`.
