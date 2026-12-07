# Verdict: Console phone layout prototype

**Question.** Which phone layout should the Console use, and does it need gestures (TypeScript SPA) or not (htmx)?

**Source.** Branch `prototype/phone-layout` (throwaway, not for merging). Round 1 (`4b193c0`) compared four layouts: bottom tabs, attention feed, project-first drill-down, gestures. Round 2 (`3790a51`, `fccbd61`) is the merged design the owner approved. Run it with `git switch prototype/phone-layout && npm run prototype:phone-layout`, then open `https://my-mac-mini.tail1234.ts.net:47643/?variant=gestures` (via `tailscale serve`; or `http://100.64.0.1:47610/?variant=gestures`, since the Phone cannot resolve the short name).

## Decision

The owner approved the merged design, **Gestures** variant:

- **Navigation**: four bottom tabs, Home · Projects · Services · Files (a left sidebar at Laptop width). Each tab keeps its own stack of drill-down screens; Android Back pops screens and closes sheets.
- **Home is the inbox**: "Needs you" cards ordered by urgency (Service crashed, disk nearly full, Tailscale signed out, Quick command finished), each with the one action that resolves it; then Pinned projects, Also running, Recent Quick commands, Earlier. The unread count is a badge on the Home tab. Host health is a pill in Home's header that opens the Host health screen.
- **Projects**: search, Pinned first, a Remote Control switch on every row. The Project screen holds Remote Control, Pin, spawn mode (this folder / a new worktree), Quick commands (ones marked "confirm before running" open a confirmation), Services, git (diff, commit, push with a confirmation) and a link into Files. The bottom bar holds "Open in Claude app" or "Start Remote Control".
- **Services**: grouped by Compose project with "Restart all"; crashed rows get an inline Restart; the Service screen has Stop/Start, a Preview switch with link, and live logs that follow the tail.
- **Files**: breadcrumbs, a ⋯ menu per row (Start Claude here, Rename, Move to Trash with Undo), a + button for new file/folder, and a file viewer with an Edit/Save bottom bar. **Start Claude here works on any folder, including `~` itself** (the only change the owner asked for; GLOSSARY updated).
- **Thumb zone**: each screen's main action sits in a bottom bar just above the tabs. Tap targets are at least 48px.
- **Gestures on top of taps**: swipe a row left for its two most-used actions (Projects: Pin, Claude · Services: Logs, Restart · Files: Rename, Trash), pull to refresh on the four root screens, drag a sheet down to close it. Every gesture has a tap equivalent.
- **States to build**: Host unreachable (banner, controls disabled, last-known data shown), loading (skeleton rows), an action that fails (inline error with the reason and a way to the logs), empty Home ("All quiet"), empty folder, no search results, busy spinners on every action.

**Rendering.** Gestures means a TypeScript SPA embedded in the Go executable: see ADR 0004.

## Open

- **Design and branding.** The owner approved the structure and interactions but wants a dedicated design and branding pass (identity, colour, type, iconography, motion) before or alongside the first build slice. The prototype's tokens (dark/light, one accent, status colours) are a starting point, not the brand.
- Gestures and Android Back behaviour were only checked in a desktop headless browser; verify them on the Phone in the first build slice.

## Amendment (2026-12-07, ADR 0006)

Claude sessions now run inside the Console. Changes to the approved layout, to be designed and approved through the UI process before they are built:

- **Navigation**: five bottom tabs, Home · Sessions · Projects · Services · Files.
- **Sessions** (new): the Sessions board, every Claude session grouped by Session status (Needs you, Working, Done, Failed; Ended under them), with a "New session" bottom bar. Tapping a Console-started session opens its Terminal screen.
- **Terminal screen** (new): the session's terminal, a key bar and a composer above the tabs.
- **Home**: sessions that need the owner join the "Needs you" cards, with Open as their action.
- **Projects**: the Remote Control switch is replaced by the Project's session count and status; the Project screen lists its sessions (and past ones with Resume) instead of Remote Control and spawn mode; its bottom bar is "New session". Swipe actions become Pin, New session.
- **Files**: "Start Claude here" starts a session in that folder.
