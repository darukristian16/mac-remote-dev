# 01: Bare Console reachable from the Phone

**What to build:** The owner opens the Console on the Phone and the Laptop and gets the empty shell of the approved design: four tabs (Home, Projects, Services, Files) with per-tab drill-down stacks and Android Back, skeleton loading, a "Host unreachable" banner when the API stops answering, styled by `docs/design/DESIGN.md` (tokens, IBM Plex, Lucide, status shapes). It is one Go executable that joins the tailnet as its own device `console` through tsnet, embeds the TypeScript SPA (ADR 0004) and serves a JSON API plus SSE. Only the Laptop and Phone get in. Both test seams from the spec exist from here on.

**Blocked by:** None (can start immediately)

**Status:** done

- [x] The executable joins the tailnet as `console` with a persistent state folder and serves the SPA over HTTPS at the tailnet name
- [x] A request from a device other than the Laptop or Phone gets 403 on every endpoint; the caller resolver is injectable in tests
- [x] The SPA shell shows the four tabs, keeps a separate stack per tab, and Android Back pops a screen or closes a sheet
- [x] Loading shows skeleton rows; losing the API shows the Host-unreachable banner with controls disabled (no control changes the Host yet; `useHostReachable()` is the switch later slices use)
- [x] Design tokens, fonts and icons match DESIGN.md; licence texts for IBM Plex (OFL) and Lucide (ISC) ship with the executable
- [x] API-seam test harness exists: the handler runs in process without tsnet, with configurable paths for external programs and a library of fake programs that record arguments and play scripted results
- [x] One Playwright smoke test runs the built executable with fakes and checks the four tabs and Back
- [x] Opened from the real Phone over the tailnet (manual): installed as an app; the four tabs, the stacks and Android Back behave as specified

Spec: `.scratch/console/SPEC.md`.
