# The Console's front end is a TypeScript SPA

The phone layout prototype settled the open question from ADR 0002: the owner chose the **Gestures** variant, which keeps every action reachable by tap but adds swipe-left row actions, pull-to-refresh and drag-down-to-close sheets on top. Those need client-side gesture handling and local UI state, so the Console's page is a TypeScript single-page app, built to static files and embedded in the Go executable, which serves it and a JSON API (with server-sent events for live logs and Home) over tsnet.

## Considered Options

- **htmx from the Go executable**: the Plain variant showed that every screen and action fits server rendering, and the gestures could be bolted on with about 100 lines of hand-written JS. Rejected because gestures, optimistic switches, per-tab navigation stacks and Android Back handling all live on the client; once that much state is in the browser, a typed SPA is simpler than htmx plus a growing pile of untyped JS.

## Consequences

- Two languages in the repo (Go on the Host, TypeScript in the page); the build embeds the SPA's output, so the Console still ships as one executable under launchd.
- The Go side is an API, not a templating layer: every action in the prototype becomes an endpoint, and live views (logs, Quick command output, Home) are SSE streams.
- Every gesture keeps a tap equivalent (row buttons, close buttons, Back), so nothing depends on a gesture working.
