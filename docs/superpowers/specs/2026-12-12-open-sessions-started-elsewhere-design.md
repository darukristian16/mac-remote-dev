# Open sessions started elsewhere (issue 24): design

Status: draft for owner approval, 2026-12-12. Issue: `.scratch/console/issues/24-open-sessions-started-elsewhere.md`.

## Why

Claude sessions started in the owner's own tmux (Ghostty or Termius, e.g. `odoo-dev`) already appear on the Sessions board through hooks, but their rows have no Open: only sessions the Console started open a Terminal screen. The owner wants to open them from the Phone and steer them there (answer a question, press Esc or ⇧Tab, send a line), the same as a Console session.

## Goals

- Open on an outside row shows that session's Claude on the Terminal screen, with the same key bar and composer.
- The owner's own tmux (sessions, windows, panes, their attached Ghostty client) is not changed by opening or closing.
- The view shows Claude only. It cannot reach another window, pane or session, and it ends when Claude leaves the pane.
- Nothing the Console does can end an outside session (ADR 0005).

## Non-goals and anti-goals

- No bare shell on the Phone through this path (anti-goal: a way into the owner's other windows).
- No Open for plain Ghostty sessions (no tmux). The row says so and gives the way to start next time in tmux.
- No screen reading or mirroring, no taking over or moving the owner's pane.
- Not changing any tmux option on the owner's server, only on the view session we create.

## Approaches

| | How | Trade-off |
|---|---|---|
| **A. Grouped view session (chosen)** | `new-session -d -t <pane's session> -s cv-<id8>` on the owner's server, current window set to the pane's window, then attach it like a Console session | Shares the owner's windows, so Claude's screen and input are the real ones. Needs locking down keys on the view session only. Matches the issue. |
| B. Attach the owner's session directly | `attach -t <owner's session>` | Switching windows moves the owner's Ghostty client too, and keys reach every window. Rejected. |
| C. Mirror the pane's text (`pipe-pane` or capture) | Stream output, send keys with `send-keys` | Not the real terminal, loses colour and full-screen drawing, and is screen reading (already rejected). Rejected. |

**Sizing (owner decided: the Phone sets the size).** Measured on tmux 3.8 with real ptys: `window-size` is `latest`. With Ghostty at 120×40 and the Phone at 48×29 attached to the grouped session, the shared window became 48×28 and went back to 120×39 as soon as Ghostty was used (or the Phone detached). Other windows were untouched. So the Phone is usable and Ghostty shrinks only for that one window while the Phone is the latest client. The view session sets `status off` so the Phone gets all 29 rows (the status bar cost one).

## Design

**What the Console remembers per outside session:** the hook already sends `$TMUX` and `$TMUX_PANE`. Today the Console drops the pane unless the server is its own. New: for a session it does not own, keep the server socket path (the part of `$TMUX` before the first comma) and the pane id, in memory and in `sessions.json` (the path only, no other tmux data). The board's session record gains a field saying whether it can be opened: `openable` (true only when validation below passes now), and for the rest a reason: `outside_tmux` ("Started outside tmux") or a refusal text.

**Validation (at every Open, not only when the event arrives):**
1. The path is absolute, `Lstat` says it is a socket (not a symlink), owned by the Console's own user, not group- or world-writable, and is not the Console's own tmux socket (its own sessions use the owned path).
2. The pane is asked from that server (`display-message -p -t %N`) and exists there; the pane id never crosses servers.
3. The pane's current command is Claude (to be measured on the Host: the process may show as `claude` or its version; the builder measures this on real claude and decides the check from what is seen).
4. The pane is its window's only pane, or already the active one. If not, no Open and the row says "Claude shares its window with other panes" (my call: selecting another pane would change the owner's window; refusing is safe).

**Open:** the Terminal screen's WebSocket for an outside row creates `cv-<id8>` grouped with the pane's session, sets on that session only: `status off`, `destroy-unattached on`, no prefix (`prefix None`, `prefix2 None`), and keys that would reach other windows or panes disabled, then selects the pane's window and attaches. `destroy-unattached` makes tmux remove the view when its last client leaves, which covers the Terminal screen closing, a browser drop and a Console crash. Only the window's current window is set on the view session; nothing is selected or moved on the owner's side.

**Locking the keys (builder to measure, with tests):** the owner's root-table bindings (their tmux.conf) apply to every client, so the prefix alone is not enough. The builder finds, on tmux 3.8, a way to make the view session pass keys to Claude but ignore bindings (candidates: the session option `key-table` pointing at an empty table, or `attach -f` flags). Requirement, in tests: with a root binding that switches windows in the owner's config, the view still shows only Claude's window. Esc and ⇧Tab from the Phone must reach Claude unchanged (checked in a real tmux run, not with `claude -p`).

**Close:** while a view is open the Console checks the pane once a second and also reacts to hooks. It closes the WebSocket with the "session ended" code and kills the view session when: the hook session gets `SessionEnd`, the pane is gone, or the pane's command is no longer Claude. The Terminal screen then shows the existing ended state. On Console start and on `console off`, it removes any `cv-*` session on the outside servers it has recorded (belt and braces next to `destroy-unattached`). It never kills or detaches anything that is not `cv-*`.

**Board:** an outside tmux session shows Open. A session with no `$TMUX` shows "Started outside tmux" and no Open. A refused one shows its reason, no Open.

**Docs:** runbook adds the `cc` alias (`tmux new -A -s cc-$(basename $PWD) claude`), how a tmux-hosted session shows up, and the sizing behaviour above. SPEC line "does not attach a Terminal screen to a pane it does not own" and ADR 0006 are amended.

## Tests

- Go, two real tmux servers on private sockets (the Console's and an "owner" one): open an outside pane, the owner's sessions and windows are unchanged after; Claude (a fake program) exits, so the view closes and the screen reports ended; a pane gone does the same.
- Refused: `$TMUX` pointing at a regular file, a symlink, another user's or group-writable socket, the Console's own socket, or a pane id that exists only on the other server.
- Keys: a root binding in the owner's config does not reach another window from the view; Esc and ⇧Tab arrive unchanged.
- Cleanup: Console restart and off remove `cv-*` and never touch other sessions.
- Playwright: Open on an outside row; a no-tmux row has no Open and says why; a refused row says why.

## Left to the builder

The exact key-locking mechanism and the "is Claude" check (both measured, see above); the board's wording for refusals; how the field reaches the SPA.

## Not verified yet

Real claude as the pane's process; keys through the grouped session on the Phone itself (the owner checks on the Phone after the build).
