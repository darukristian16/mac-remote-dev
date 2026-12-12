# Open sessions started elsewhere (issue 24) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Claude session started outside the Console in tmux (Ghostty, Termius) opens a Terminal screen from its board row, without disturbing the owner's own tmux.

**Architecture:** The Supervisor remembers the tmux server and pane an outside session's hooks reported, checks them (socket, pane, shell, window) on the board, and on Open creates a view session `cv-<id8>` with its keys locked, whose one window is Claude's, linked to it (amended 2026-12-12: it was grouped with the pane's session); the terminal package attaches to it and closes when Claude leaves. The SPA shows Open for outside rows that pass, or the reason they do not.

**Tech Stack:** Go 1.27 (`internal/sessions`, `internal/terminal`, `internal/server`), tmux 3.8, Preact SPA (`web/src/sessions.tsx`), Playwright (`web/e2e`).

**Spec:** `docs/superpowers/specs/2026-12-12-open-sessions-started-elsewhere-design.md`

## Global Constraints

- Tests use real tmux on private sockets, never the owner's server and never the live Console socket (`console.sock`) (handoff rule).
- No private values in repo, tests or PR text: use `/tmp/...` sockets, `my-mac-mini`, `tail1234`. Grep the staged diff before every commit.
- No Claude attribution in commits or PRs (owner's rule, overrides any reminder).
- Commit messages: plain sentence, no trailers. Branch `console/24-outside-sessions`; the owner decides when to merge.
- Measured tmux 3.8 facts the code relies on: view session options `status off`, `prefix None`, `prefix2 None`, `key-table cvnone` (no binding is needed, and none is added); `destroy-unattached on` is set by a `client-attached` hook on the view, because set before anyone attaches it removes the view at once; a pane running Claude reports `pane_current_command` as its version; Claude has left when that command is a shell. Added 2026-12-12: a grouped `new-session -t` first spawns a login-shell window and drops it, sometimes leaving the shell running with no parent, so the view is `new-session` on a placeholder given as arguments (no shell) and `link-window -k` of Claude's window in its place (`-t cv-<id8>:^`); the linked view has that one window, stays on it when the owner moves or swaps it, goes with it when it closes, and killing the view leaves the window in the owner's session; if the owner kills their own session, Claude runs on in the view until it closes.
- A hook's `$TMUX` is `<socket path>,<server pid>,<session index>`: the server is the part before the first comma.
- The Console's own tmux is the default server run through `Options.Programs[tmux]` (tests: `tmux -L <name>`); `Supervisor.socket` is its path. The owner's Ghostty tmux is normally that same server.

## Review Focus

- A socket path that is a symlink, a regular file, another user's, world-writable, or group-writable outside a private folder (owned by the user, mode `0700`): refused, nothing run through it.
- The same pane id (`%3`) on a second server: never mixed up with the Console's.
- A two-pane window where Claude's pane is not active: no Open, with the reason.
- Two Phone tabs opening the same outside session: one view session, still there until the last leaves.
- A pane that exits while the Terminal screen is open: the screen shows ended and no `cv-*` is left behind.
- The owner's `tmux.conf` has a root binding that switches windows: the view stays on Claude's window.

---

### Task 1: Remember where an outside session runs

**Files:**
- Modify: `internal/sessions/status.go` (`track`, `applyHook`, `trackFor` callers, `withTrack`), `internal/sessions/sessions.go` (`Session`), `internal/sessions/board.go` (`load`, `save`)
- Test: `internal/sessions/status_test.go`, `internal/sessions/board_test.go`

**Interfaces:**
- Produces: `track.server string` (the hook's tmux server path, kept only for a session the Console does not own, cleaned, absolute, no NUL), `track.pane` (unchanged field, now also set for outside sessions on other servers); `Session.Openable bool` `json:"openable,omitempty"` and `Session.Why string` `json:"why,omitempty"` (filled in Task 2, zero here); board file entries carry `pane` and `server` for outside sessions (type `boardEntry` = `Session` plus `Pane`, `Server` string fields with `omitempty`); neither is in the API JSON of `Session`.

- [ ] **Step 1: Failing tests.** In `status_test.go`: `TestAnOutsideSessionOnAnotherServerKeepsItsPaneAndServer` (hook with `$TMUX` `/tmp/other/sock,1,0`, pane `%7`, a session id the Console does not own: `s.others[id].t.pane == "%7"` and `.server == "/tmp/other/sock"`; and it does not match an owned session whose pane is also `%7` on the Console's server). `TestAnOutsideSessionOnTheConsolesServerKeepsServer` (server `ourSocket`). `TestHookWithoutTmuxKeepsNoPane` (empty `$TMUX`: pane and server empty). In `board_test.go`: `TestBoardFileKeepsPaneAndServerOfAnOutsideSession` (save, new Supervisor with the same `Board`, `others[id].t.pane/server` equal; the API `json.Marshal(List())` contains neither string).
- [ ] **Step 2: Run** `go test ./internal/sessions -run 'OutsideSession|BoardFileKeeps|HookWithoutTmux' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** In `applyHook`, split `$TMUX` once (`server, _, _ := strings.Cut(tmux, ",")`). Keep today's rule for matching an owned session (the pane counts only on the Console's server). Separately, if the session ends up not owned, set `t.server = filepath.Clean(server)` and `t.pane = pane` when `pane` matches `paneID` and `server` is absolute without NUL. Add `boardEntry` in `board.go`; `save` writes it from `others[..].t`, `load` restores `pane`/`server` into the track. Add the two `Session` fields.
- [ ] **Step 4: Run** the same command. Expected: PASS; then `go test ./internal/sessions -count=1` all PASS.
- [ ] **Step 5: Commit** `git add -A && git commit -m "Remember which tmux server and pane an outside session runs in"`.

### Task 2: Check an outside session's pane and show it on the board

**Files:**
- Create: `internal/sessions/outside.go`, `internal/sessions/outside_test.go`
- Modify: `internal/sessions/status.go` (`check`, `paneGone` callers, `withTrack`), `internal/sessions/sessions.go` (`tmux` helper)

**Interfaces:**
- Consumes: `track.server`, `track.pane`, `Session.Openable`, `Session.Why` (Task 1).
- Produces:
  - `func (s *Supervisor) tmuxOn(ctx context.Context, server string, args ...string) (string, error)`: runs tmux like `s.tmux`, adding `-S server` when `server != "" && server != s.socket`.
  - `func checkSocket(path string, uid int) error`: nil only if `path` is absolute, `Lstat` is a socket (not a symlink), owned by `uid`, not world-writable, and, if group-writable, its parent is per `Lstat` a directory owned by `uid` with mode `& 0o077 == 0`.
  - `type paneFacts struct { Exists bool; Command string; Panes int; Active bool; Session string; WindowID string }`
  - `func (s *Supervisor) inspect(ctx context.Context, server, pane string) (paneFacts, bool)`: one `display-message -p -t pane` with a tab-separated format of `#{pane_id}`, `#{pane_current_command}`, `#{window_panes}`, `#{pane_active}`, `#{session_name}`, `#{window_id}`; `false` when tmux cannot be read (keep what we know).
  - `func atShell(cmd string) bool` (true for `sh bash zsh fish dash ksh tcsh`, also with a leading `-`).
  - `func (s *Supervisor) refusal(server string, f paneFacts) string`: `""` when the pane may be opened, else the owner-facing reason. Exact texts: `"Started outside tmux. Start it with the cc alias to open it here."` is not here (Task 2 board step); here: `"This tmux server is not the owner's"` (socket check failed), `"Claude is no longer in this pane"` (`!f.Exists` or `atShell`), `"This is a Console session: open it from its own row"` (`Session` has prefix `cs-`), `"Claude shares its window with other panes"` (`Panes > 1 && !Active`), `"This is a Console view"` (prefix `cv-`).
  - Board: `withTrack` sets, for a session the Console does not own that is not Ended: `Why = "Started outside tmux. Start it with the cc alias to open it here."` when `t.pane == ""`; else `Why = t.refusal` when non-empty; else `Openable = true` once checked. Fields on `track`: `refusal string`, `checked bool`.

- [ ] **Step 1: Failing tests** in `outside_test.go`, with a real tmux (helper `newServer(t) (sock string, run func(args ...string) string)` that starts `tmux -S <tmp>/s -f /dev/null` and kills it in `t.Cleanup`). Names and assertions: `TestCheckSocketAcceptsOwnSocket` (nil), `TestCheckSocketRefusesRegularFileSymlinkAndWritableSocket` (three subtests: a plain file; a symlink to a real socket; a socket after `chmod 0o666`; each non-nil), `TestInspectReadsAPane` (a window with `sleep 600`: `Exists`, `Command=="sleep"`, `Panes==1`, `Active`), `TestInspectNamesAPaneThatIsGone` (`%999`: `Exists==false`, ok true), `TestRefusalTexts` (table over the five texts above), `TestAtShell` (`zsh`, `-zsh`, `bash` true; `2.1.346`, `claude`, `node` false), `TestBoardShowsOpenableForACheckedOutsideSession` (hook a foreign session with that server and pane; run `s.check(ctx, true)`; `board(...).Openable`), `TestBoardSaysStartedOutsideTmuxWithoutAPane`, `TestBoardShowsTheReasonWhenRefused` (two panes, Claude's not active), `TestShellInThePaneEndsTheSession` (pane command `sh`: after `check`, `Status == Ended`).
- [ ] **Step 2: Run** `go test ./internal/sessions -run 'CheckSocket|Inspect|Refusal|AtShell|Board|ShellInThePane' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the functions above in `outside.go`. In `check`, for non-owned live tracks with a pane, call `inspect` when `!t.checked || panesToo`: store `t.refusal`, `t.checked`; an `Exists == false` or `atShell` pane sets `Ended` as `paneGone` does today (replace `paneGone` with `inspect`). The socket check runs with `os.Getuid()`; skip it for `server == s.socket`.
- [ ] **Step 4: Run** the command from Step 2, then `go test ./internal/sessions -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "Check an outside session's pane and show on the board whether it can open"` (after `git add -A`).

### Task 3: The view session

**Files:**
- Create: `internal/sessions/view.go`, `internal/sessions/view_test.go`
- Modify: `internal/sessions/sessions.go` (`Supervisor.views`), `internal/sessions/off.go` (`Shutdown`), `internal/sessions/sessions.go` (`Run`)

**Interfaces:**
- Consumes: `tmuxOn`, `inspect`, `refusal`, `checkSocket` (Task 2); `track.server/pane`.
- Produces:
  - `type View struct { Server, Name string }` (`Server == ""` means the Console's own server).
  - `func (s *Supervisor) OpenView(ctx context.Context, id string) (View, <-chan struct{}, error)`: for a running outside session `id` (its row's id, or its Claude hook id): re-validates (errors carry the refusal text as `ErrRefused`-wrapped message), creates `cv-<id8>` (or reuses it and counts one more user), applies the measured options, links the pane's window into it (`link-window -k -s <window_id> -t cv-<id8>:^`; was `select-window` in a grouped session), and returns it with a channel that closes when Claude has left (session Ended, pane gone, pane at a shell), polled with `Options.Poll`.
  - `func (s *Supervisor) CloseView(ctx context.Context, v View)`: counts one user down; kills the view session when none remain.
  - `func (s *Supervisor) SweepViews(ctx context.Context)`: on the Console's own server and on every `server` of a known outside track, kills sessions named `cv-*` and nothing else. Called at the start of `Run` and in `Shutdown` before ending sessions.
  - `var ErrRefused = errors.New("refused")` (wrapped with the reason).

- [ ] **Step 1: Failing tests** in `view_test.go`, real tmux, two servers (the Supervisor's own `-L` server through a fake-free `Programs`, and an "owner" server on a `-S` path): `TestOpenViewOnAnotherServerLeavesTheOwnersTmuxAsItWas` (before/after `list-sessions` of the owner's server differ only by `cv-*`; the owner's current window unchanged; `show -t cv-… status` is `off`), `TestOpenViewOnTheConsolesOwnServer`, `TestViewKeysStayOnClaudesWindow` (owner config has `bind -n M-Right next-window`; a pty client attached to the view sends `\x1b[1;3C` and `\x02n`; the view's window index is unchanged; a `cat -v` pane saw both sequences and `\x1b[Z`), `TestTwoOpensShareOneViewAndTheLastCloseRemovesIt`, `TestViewClosesWhenClaudeLeaves` (pane's command becomes a shell: the returned channel closes within 3 polls and the `cv-*` session is gone), `TestViewClosesWhenThePaneIsGone`, `TestOpenViewRefusesAForeignFileSocket`, `TestOpenViewRefusesOnAnotherServersPaneId` (the pane id exists only on the Console's server), `TestSweepViewsKillsOnlyViews`, `TestShutdownSweepsViewsAndLeavesOutsideSessions` (ADR 0005: the owner's `odoo-dev`-style session survives `Shutdown`). Use a Go pty client (`github.com/creack/pty`, already a dependency).
- [ ] **Step 2: Run** `go test ./internal/sessions -run 'View|Sweep' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** Create with `new-session -d -s cv-<id8> /bin/sleep 10` and `link-window -k` of the pane's window (amended 2026-12-12; was `new-session -d -t <pane's session> -s cv-<id8>`, which left login shells behind); then `set-option -t cv-<id8>` for the options; a `client-attached` hook that sets `destroy-unattached on` (no key binding). Reference counts live in `Supervisor.views map[string]*viewUse` under `s.mu`. A view is only created for a session whose latest `inspect` passes `refusal == ""`.
- [ ] **Step 4: Run** the command from Step 2, then `go test ./internal/sessions -count=1`. Expected: PASS. Run `go test ./internal/sessions -run 'View' -count=5` to catch flakes.
- [ ] **Step 5: Commit** `git commit -m "Open an outside session through a locked view session"` (after `git add -A`).

### Task 4: Terminal screen for an outside session (server side)

**Files:**
- Modify: `internal/terminal/terminal.go` (`Attach`), `internal/server/server.go` (`sessionTerminal`)
- Test: `internal/server/sessions_test.go` (or a new `internal/server/outside_test.go`)

**Interfaces:**
- Consumes: `Supervisor.OpenView`, `CloseView`, `View` (Task 3).
- Produces: `func Attach(w http.ResponseWriter, r *http.Request, tmuxPath string, server string, target string, gone <-chan struct{})`: like today, with `-S server` added to the `tmux attach-session` command when `server != ""`, and when `gone` closes the WebSocket closes with `Ended` ("session ended"). A `nil` `gone` never fires (owned sessions pass nil and `""`).
- Behaviour: `GET /api/sessions/{id}/terminal` for an id that is not one the Console runs: `OpenView`; a refusal is HTTP 409 `{"error": <reason>}` before the upgrade; on a view the attach target is `View.Name` and `CloseView` runs when the connection ends.

- [ ] **Step 1: Failing tests:** `TestTerminalAttachesToAnOutsideSession` (server test with the real-tmux helper from `sessions_test.go`: hook an outside session in, open the WebSocket, send size, write `hello\n` to a `cat` pane, read it back), `TestTerminalClosesWithEndedWhenClaudeLeaves` (pane's command becomes a shell → close code 4000), `TestTerminalRefusesAnOutsideSessionWithTheReason` (409 and the refusal text), `TestClosingTheTerminalRemovesTheView` (after close, no `cv-*`), `TestOwnedTerminalIsUnchanged` (existing owned test still passes).
- [ ] **Step 2: Run** `go test ./internal/server ./internal/terminal -run 'Terminal|Outside' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** `Attach`'s extra parameters and the handler branch. A `View` whose `Server == ""` attaches with no `-S`.
- [ ] **Step 4: Run** `go test ./... -count=1` (Go side). Expected: PASS apart from the two known flaky tests named in the handoff; re-run those alone if they fail.
- [ ] **Step 5: Commit** `git commit -m "Terminal screen for an outside session"` (after `git add -A`).

### Task 5: The board row and the Terminal screen in the app

**Files:**
- Modify: `web/src/sessions.tsx` (`Session` type, `opens`, `SessionRow`, `SessionScreen`), any component that offers Scrollback or End for the session (find with `grep -n "scrollback\|owned" web/src/*.tsx`)
- Test: `web/e2e/sessions.spec.ts` (phone project), `web/e2e/console.ts` helpers if needed

**Interfaces:**
- Consumes: JSON fields `openable`, `why` (Task 2); WebSocket close 4000 and HTTP 409 (Task 4).
- Produces: `opens(x)` is true for an owned session that is running with `tmux`, or for an outside one with `openable`. Row text for an outside session that is not openable and not ended: `x.why` (replacing the current "Answer in the terminal on the Host." only when `why` is set). The Terminal screen for an outside session hides End (the Console never ends an outside session) and Scrollback (not offered), and keeps the key bar and composer.

- [ ] **Step 1: Failing Playwright tests** (phone, real tmux on a private socket as `sessions.spec.ts` does, a second private server for the owner): `Open on an outside row shows Claude's screen and the owner's tmux is unchanged`, `A session started outside tmux says so and has no Open` (hook sent with no `$TMUX`), `A refused outside session shows why and has no Open` (two-pane window), `The screen says ended when Claude leaves` (pane's command becomes a shell), `End is not offered for an outside session`.
- [ ] **Step 2: Run** `cd web && npx playwright test sessions.spec.ts --project=phone -g 'outside'`. Expected: FAIL.
- [ ] **Step 3: Implement** the changes above. Visible change: take a 393 px screenshot of the board with one Open row, one "Started outside tmux. Start it with the cc alias to open it here." row and one refused row (ui-consistency rules in this repo's handoff: a checker with one planted fault).
- [ ] **Step 4: Run** `make e2e`. Expected: all 40 existing tests plus the new ones pass; the one known desktop flake (Scrollback drag) may need a re-run alone.
- [ ] **Step 5: Commit** `git commit -m "Open outside sessions from the board"` (after `git add -A`).

### Task 6: Docs and issue

**Files:**
- Modify: SPEC line "does not attach a Terminal screen to a pane it does not own" in `.scratch/console/SPEC.md`, `docs/adr/0006-claude-code-runs-inside-the-console.md` (amendment dated 2026-12-12, issue 24), the runbook (find with `grep -rln "Runbook\|runbook" docs`), `.scratch/console/issues/24-open-sessions-started-elsewhere.md`

- [ ] **Step 1:** Runbook: the `cc` alias (`tmux new -A -s "cc-$(basename "$PWD" | tr .: __)" claude`), how a tmux-hosted session shows on the board, that the Phone sets the size of that one window while attached (measured 48×28 against 120×40, back as soon as Ghostty is used), that a plain Ghostty session cannot be opened, and a row for the owner's Phone check marked "not yet checked" (the owner's word is recorded only after they say it works).
- [ ] **Step 2:** Amend the SPEC and ADR 0006 as the issue says (linked view session, Claude only, never across servers, Console off never ends an outside session). Set issue 24's status to `done` only after the owner's Phone check; until then `built, needs Phone check`.
- [ ] **Step 3: Verify** `git add -A` then grep the staged diff for the private values in the handoff's rule 2; expected: no output.
- [ ] **Step 4: Commit** `git commit -m "Docs: open sessions started elsewhere"` (after `git add -A`).

## Final checks (after Task 6)

- [ ] `make test` and `make e2e` pass.
- [ ] A real run: in a throwaway folder, with a fake `CONSOLE_HOOK_SOCKET` and a real `claude` in a private tmux server, confirm Open, Esc and ⇧Tab reach Claude and that closing leaves no `cv-*`. Never use the live Console socket.
- [ ] Install with `scripts/setup-host.sh </dev/null` only when the owner says so; the Phone check is theirs.
