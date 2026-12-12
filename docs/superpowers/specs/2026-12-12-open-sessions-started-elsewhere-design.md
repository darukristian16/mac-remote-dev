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

**Sizing (owner decided: the Phone sets the size).** Measured on tmux 3.8 with real ptys: `window-size` is `latest`. With Ghostty at 120×40 and the Phone at 48×29 attached to the grouped session, the shared window became 48×28 and went back to 120×39 as soon as Ghostty was used (or the Phone detached). Other windows were untouched. So the Phone is usable and Ghostty shrinks only for that one window while the Phone is the latest client. With the Phone and the Laptop both attached, the window takes the size of whichever was used last. The view session sets `status off` so the Phone gets all 29 rows (the status bar cost one).

## Design

**What the Console remembers per outside session:** the hook already sends `$TMUX` and `$TMUX_PANE`. Today the Console drops the pane unless the server is its own. New: for a session it does not own, keep the server socket path (the part of `$TMUX` before the first comma) and the pane id, in memory and in `sessions.json` (the path only, no other tmux data). The board's session record gains a field saying whether it can be opened: `openable` (true only when validation below passes now), and for the rest a reason: `outside_tmux` ("Started outside tmux. Start it with the cc alias to open it here.") or a refusal text.

**Validation (at every Open, not only when the event arrives):**
1. The server is either the Console's own tmux server (the default one, where Ghostty's tmux normally runs too: the Console already trusts it) or a socket from `$TMUX` that passes: absolute path, `Lstat` says it is a socket (not a symlink), owned by the Console's own user, not world-writable, and, if it is group-writable, inside a real folder (not a symlink) of that user with no group or other permissions. Group write is allowed there because tmux 3.8 (umask 022) makes its default and `-L` sockets `srw-rw----` inside a `drwx------` per-user folder. Anything else is refused.
2. The pane is asked from that server (`display-message -p -t %N`) and exists there; the pane id never crosses servers. Its session is not one the Console started (`cs-`, they open the usual way) or a view (a session tagged `@console-view`; the owner may name a session `cv-…` too, and a pane there opens).
3. Claude is still in the pane. Measured on the Host (claude 2.1.346, tmux 3.8): a pane running Claude reports `pane_current_command` as its version (`2.1.346`), not `claude`. So "Claude left" is judged the way the issue words it, "the pane is back at a shell": the command is a shell (`sh`, `bash`, `zsh`, `fish`, `dash`, `ksh`, `tcsh`). Not "the command is no longer `claude`": whether a tool Claude runs can change the pane's foreground command is unmeasured, and that rule could close the view in the middle of a tool call. A pane kept after its process exited (`remain-on-exit`) still names that process; it is dead (`pane_dead`), and counts as Claude gone too.
4. The pane is its window's only pane. If not, no Open and the row says "Claude shares its window with other panes" (selecting another pane would change the owner's window, and tmux draws every pane of the window on the Phone; refusing is safe). Amended in the final review: this was "only pane, or already the active one", which drew the owner's other pane beside Claude's.

**Open:** the Terminal screen's WebSocket for an outside row creates, in one tmux command (which stops at the first part that fails), `cv-<id8>` grouped with the pane's session, tags it `@console-view 1` (so no untagged view ever exists), sets on that view session only `status off`, `prefix None`, `prefix2 None`, `key-table cvnone` and a `client-attached` hook that sets `destroy-unattached on`, selects the pane's window in it and, last, sets a `session-window-changed` hook on it that kills it; then attaches. When Claude's window closes, a grouped session moves to another of the owner's windows: that hook removes the view at once instead. It also fires, with Claude alive, when the owner moves Claude's window (`move-window`) or joins Claude's pane to another window (`join-pane`): then tmux ends the attach without the Console closing the view, and the Console judges Claude's pane at that moment. Claude still there closes the WebSocket for the page to try again (with the board's reason, "Claude shares its window with other panes" after a join, else "Claude's window moved"), so after a move the page reconnects on its own; Claude gone closes it as ended (4000). The hook stays, as it is what keeps another window off the Phone. It is stored on the view only, and did not fire when the owner switched windows, split or closed another window (also with `renumber-windows on`), selected panes elsewhere, added a window or resized (measured, tmux 3.8). Not `window-pane-changed` (tmux 3.8 stores it on the owner's window, where it stays after the view is gone) nor `window-layout-changed` (it removed the view before any client attached). If a session of the owner's (untagged) already has the view's name, the Open is refused and that session is left alone. The hook is needed because on tmux 3.8 setting `destroy-unattached` before anyone attaches removes the view at once. `destroy-unattached` makes tmux remove the view when its last client leaves, which covers the Terminal screen closing, a browser drop and a Console crash. Nothing is selected or moved on the owner's side (the current window is per session).

**Locking the keys (measured, tmux 3.8, with a root binding `bind -n M-Right next-window` in the owner's config):** by default Alt-Right and prefix+n both switched windows from the view. With `prefix None` alone Alt-Right still did. With `prefix None`, `prefix2 None` and `key-table cvnone` neither moved the view, and Alt-Right, ^B n, ⇧Tab and text all reached the pane unchanged. No `cvnone` binding is needed: the Console adds no key bindings. Tests pin this.

**Close:** while a view is open the Console reads, every 200 ms, what the view shows (one `display-message` per open view): Claude's pane alone in its window, not dead and not at a shell. Another pane there (the owner split Claude's window, selected another pane of it, or swapped another window into its place, which fires no hook) closes the WebSocket for the page to try again, with the board's reason "Claude shares its window with other panes"; a new Open is judged afresh. Claude gone closes it with the "session ended" code (4000) and kills the view. A `SessionEnd` that is an exit (reason `prompt_input_exit` or `logout`) closes a view at once when it comes from the view's tmux server and pane and the session that ended is the view's row or the row `/clear` led it to (its `next`): after `/clear` the view was opened on the first row and the exit arrives on the next. Any other end is left to the poll: `/clear` (reason `clear`) and an in-session `/resume` (reason `resume`) go on in the pane, and a nested `claude -p` run by Claude's Bash tool has the same `$TMUX_PANE` and a session id of its own. The hooks are async and a killed claude sends none, so the poll stays the backstop. What remains: after a split, a select-pane or a swap-window the owner's other pane can show until the next poll (up to about 0.2 s), and after a plain split, which makes the new pane the active one, what the Phone types or sends in that time can go into it; so can the shell behind a Claude typed at a shell prompt that is killed or crashes. `/clear`'s `SessionEnd` does not close it, so `/clear` keeps the view. `/clear` sends `SessionEnd` with reason `clear`, then `SessionStart` with source `clear` (claude 2.1.346); the Console pairs the two from one pane, links the old row to the new one, and the Phone's screen follows. Known limit: the Project screen's Past sessions still offers Resume for the conversation from before the `/clear`. The Terminal screen then shows the existing ended state. On Console start and on `console off`, it removes every session tagged `@console-view` and named `cv-…` on its own server and the outside servers it has recorded (belt and braces next to `destroy-unattached`), by session id; closing a view kills it only if it is tagged, checked in the same tmux command. It never kills or detaches a session without the tag, whatever its name. `console off` removes the views only once it has ended the Console's own sessions (if that fails the Console stays on, and so do the views; opens are refused meanwhile), then closes the WebSocket with 4001 and the screen says "The Console turned off": Claude runs on in the owner's tmux. A Console session's screen still says it ended (4000), since off ends those.

**Board:** an outside tmux session shows Open. A session with no `$TMUX` shows "Started outside tmux. Start it with the cc alias to open it here." and no Open. A refused one shows its reason, no Open.

**Docs:** runbook adds the `cc` alias (`tmux new -A -s "cc-$(basename "$PWD" | tr .: __)" claude`), how a tmux-hosted session shows up, and the sizing behaviour above. SPEC line "does not attach a Terminal screen to a pane it does not own" and ADR 0006 are amended.

## Tests

- Go, two real tmux servers on private sockets (the Console's and an "owner" one): open an outside pane, the owner's sessions and windows are unchanged after; Claude (a fake program) exits, so the view closes and the screen reports ended; a pane gone does the same.
- Refused: `$TMUX` pointing at a regular file, a symlink, another user's, world-writable or group-writable-outside-a-private-folder socket, or a pane id that exists only on the other server. The Console's own socket is not refused: it is trusted (Validation, 1).
- Keys: a root binding in the owner's config does not reach another window from the view; Esc and ⇧Tab arrive unchanged.
- Cleanup: Console restart and off remove tagged `cv-*` views and never touch other sessions, an untagged `cv-site` of the owner's included; an owner's session with a view's name makes Open refuse.
- Claude only: a split (also one that keeps Claude's pane active), a select-pane to another pane and a swap-window close the view within a poll, and a window with another pane is refused at Open; Claude's window closing removes it at once by its hook (and nothing the owner does elsewhere does); a dead pane is Claude gone; Claude's exit (`prompt_input_exit`, `logout`) of the view's row closes it at once, also after `/clear` moved the row, while `resume` and a nested session's end on the same pane do not; `move-window` reconnects and `join-pane` says shared, while a real end of the window still says ended; Console off closes with 4001 and the screen says so, and a failed Console off leaves the views.
- Playwright: Open on an outside row; a no-tmux row has no Open and says why; a refused row says why.

## Left to the builder

The board's wording for refusals; how the fields reach the SPA.

## Not verified yet

Keys through the grouped session on the Phone itself, and Esc/⇧Tab with real claude on screen (the owner checks on the Phone after the build; the byte path was measured with `cat -v`).
