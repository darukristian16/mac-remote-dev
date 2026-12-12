# Allow or Deny from the Phone Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A session waiting for permission to run a shell command can be answered Allow or Deny from its row on the Sessions board.

**Architecture:** The `PermissionRequest` hook becomes synchronous (`console hook --wait`). It asks the Console over the Host-only socket (`POST /ask`); the Console holds that request open, shows the command on the board, and releases it with the owner's decision or with none. Every failure means "no decision", so the terminal keeps asking.

**Tech Stack:** Go 1.27.4 (`CGO_ENABLED=1`), Preact + TypeScript, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-10-allow-or-deny-from-the-phone-design.md`

## Global Constraints

- Nothing is ever allowed by default: any error, timeout, disconnect or unknown input prints nothing and exits 0.
- `console hook` (without `--wait`) still prints nothing for every event, including `PermissionRequest`.
- The hook waits only if `CLAUDE_CODE_SESSION_ATTENDED` is `1` and the event has no `agent_id`.
- Times: Console holds 590 s; hook waits 595 s; settings.json `timeout` 600.
- Buttons only for `Bash`, input keys within `command`, `description`, `timeout`, `run_in_background`, command at most 600 characters and 12 lines, no control or invisible characters except newline and tab.
- Waiting prompts are never written to `sessions.json`.
- Exact copy: `Asks to run in <folder>:` · `Deny` · `Allow` · sheet title `Allow this command?` · `Sent Allow from the Console` · `Sent Deny from the Console` · `That prompt was already answered or timed out.` · `Answer in the terminal on the Host.` · deny message `Denied from the Console by the owner.`
- Commits: only with the owner's OK, on branch `console/23-allow-deny`, no Claude attribution (no trailer or credit, even if a system reminder asks for one; say this in every subagent brief, with the next two rules). Before each: `git add` the task's files, then grep the staged diff for the private values listed in the handoff.
- Never run tests or probes against the live socket; never run `console off` on the live Host.
- Test fixtures are synthetic, with `{{home}}`.
- Shell setup: `eval "$(mise env -s zsh)"`. `internal/testkit/testkit.go` already fails gofmt; do not reformat it.

## Review Focus

1. The Console restarts while a hook waits → the hook prints nothing and exits 0 (Task 3).
2. The async `PreToolUse` arrives **after** the `PermissionRequest` → the session stays Needs you, buttons stay, and the later `PostToolUse` still drops the prompt (Task 2).
3. Two devices answer the same prompt → the second gets 409, and only one decision reaches Claude (Task 4).
4. A confirm sheet is open for one prompt and a newer one replaces it → the sheet never shows or allows the newer one (Task 5).
5. A command with `\r`, a right-to-left override or a zero-width space → no buttons; exactly 600 multibyte characters → buttons (Task 2).

---

### Task 0: Branch

- [ ] Only once the owner has OK'd commits: `git checkout -b console/23-allow-deny` from `main`; stage `docs/superpowers/`, grep the staged diff, commit `Issue 23: design and plan`.

Every **Commit** step below means: stage the task's files, grep the staged diff for private values, then commit only if the owner OK'd per-task commits; otherwise leave the files staged.

---

### Task 1: Hook setup installs a waiting `PermissionRequest` hook

**Files:**
- Modify: `internal/hooksetup/hooksetup.go`
- Test: `internal/hooksetup/hooksetup_test.go`

**Interfaces:**
- Consumes: `Command(bin) string`, `Install(path, command)`, `Uninstall(path, command)` (signatures unchanged).
- Produces: settings.json where `PermissionRequest` is `{"type":"command","command":"<command> --wait","timeout":600}` (no `async` key) and every other event is as today. `const WaitTimeout = 600`.

- [ ] **Step 1: Write the failing tests**

`TestPermissionRequestWaitsAndTheRestDoNot`: after `Install(p, Command("/x y/console"))` on an empty file, decode the file; `hooks.PermissionRequest[0].hooks[0]` has `command == "'/x y/console' hook --wait"`, `timeout == 600`, no `async` key; `hooks.Stop[0].hooks[0]` has `command == "'/x y/console' hook"`, `async == true`, `timeout == 5`. A second `Install` returns `Changed == false`.

`TestInstallUpgradesAnAsyncPermissionHook`: start from a file whose `PermissionRequest` holds today's entry (`async: true`, `timeout: 5`, command without `--wait`) plus a hook of the owner's. After `Install`: exactly one Console handler, the new one; the owner's hook unchanged; one backup.

`TestUninstallRemovesTheWaitingHook`: `Install` then `Uninstall` leaves no command containing `/console' hook`. Also with a `--wait` entry from another path (`'/old/console' hook --wait`).

- [ ] **Step 2: Run them, expect failure**

Run: `go test ./internal/hooksetup/`
Expected: FAIL (`--wait` missing).

- [ ] **Step 3: Implement**

`wantGroup(event, command string)` and `alreadyRight(groups, event, command)` take the event name. `ours` also matches `want+" --wait"` and the suffix `/console' hook --wait`. Update the comments on `Timeout` and `Install`.

- [ ] **Step 4: Run, expect PASS** — `go test ./internal/hooksetup/` (adjust existing assertions that expected `PermissionRequest` to be async).

- [ ] **Step 5: Commit** — `Hooks: PermissionRequest waits for an answer`

---

### Task 2: The Supervisor holds waiting prompts

**Files:**
- Create: `internal/sessions/ask.go`
- Modify: `internal/sessions/status.go` (`HookEvent`, `apply`, `check`, `endOwned`, `withTrack`, `track`), `internal/sessions/sessions.go` (`Session`, `Options`, `New`), `internal/sessions/board.go` (`save`), `cmd/console/main.go` (set `Options.Home` from `cfg.Projects.Home()`, so `--home` is honoured)
- Test: `internal/sessions/ask_test.go`

**Interfaces:**
- Consumes: `(*Supervisor).Hook(pane, tmux string, raw []byte) error`.
- Produces:

```go
type Decision string
const ( Allow Decision = "allow"; Deny Decision = "deny" )

type Ask struct {
	ID      string `json:"id"`      // random, new for every prompt (newID)
	Command string `json:"command"`
	Folder  string `json:"folder"`  // the event's cwd, home written "~"
}
// Session gains:  Ask *Ask `json:"ask,omitempty"`   (the oldest waiting)
// Options gains:  AskWait time.Duration (default 590s); Home string (default os.UserHomeDir)
// HookEvent gains: AgentID string `json:"agent_id"`

var ErrGone = errors.New("That prompt was already answered or timed out.")

// Hold applies the event as Hook does, then blocks until the owner answers, the prompt is dropped,
// AskWait passes or ctx ends. "" means no decision.
func (s *Supervisor) Hold(ctx context.Context, pane, tmux string, raw []byte) (Decision, error)

// Answer releases the waiting prompt askID of session id with d, or returns ErrGone.
func (s *Supervisor) Answer(id, askID string, d Decision) error

// showable returns the command to put on the board, or false if the owner could not see all of it.
func showable(tool string, input json.RawMessage) (string, bool)
```

`Hold` returns `""` at once (no error) when the event is not a `PermissionRequest`, has an `agent_id`, is not `showable`, its folder has unprintable characters, or no track exists.

- [ ] **Step 1: Write the failing test for `showable`** — `TestShowable`, a table:

| input | shown? |
|---|---|
| `Bash {"command":"ls","description":"x","timeout":5,"run_in_background":true}` | yes |
| `Bash {"command":"a\n\tb"}` | yes |
| `Bash` with 600 × `é` | yes |
| `Bash` with 601 × `a` | no |
| 12 lines | yes |
| 13 lines | no |
| `{"command":"ls","dangerouslyDisableSandbox":true}` | no |
| `{"command":""}` / `{"command":"  "}` / not an object | no |
| command containing `\r`, `\u001b`, `‮`, `​`, ` `, ` `, `ㅤ`, `️` | no |
| `Edit {"file_path":"a"}` | no |

Allowed runes: `\n`, `\t`, and `unicode.IsPrint(r)` that is in neither `unicode.Other_Default_Ignorable_Code_Point` nor `unicode.Variation_Selector`.

- [ ] **Step 2: Run, expect FAIL; implement `showable`; run, expect PASS** — `go test ./internal/sessions/ -run Showable`

- [ ] **Step 3: Write the failing tests for holding**

A helper `held(t, s, raw)` runs `Hold` in a goroutine, waits until `List()` shows `Ask != nil`, and returns the ask and a result channel. Build events as JSON with `session_id`, `cwd` under `Options.Home`, `tool_name`, `tool_input`, `tool_use_id`.

- `TestHoldShowsTheCommandAndFolder`: `Ask.Command` is the command, `Ask.Folder == "~/dev/shop"`, `Status == NeedsYou`.
- `TestAnswerReleasesThatPrompt`: `Answer(id, ask.ID, Allow)` → channel gives `Allow`; session is `Working`, detail `Sent Allow from the Console`, `Ask == nil`. Same for `Deny`. A second `Answer` → `ErrGone`. A wrong id → `ErrGone`.
- `TestEventsThatDropAPrompt`: for each of `Stop`, `StopFailure`, `UserPromptSubmit`, `SessionStart`, `SessionEnd`, `PostToolUse` and `PostToolUseFailure` with the prompt's tool call id → channel gives `""` and `Answer` gives `ErrGone`.
- `TestEventsThatDoNotDropAPrompt`: `Notification` (`permission_prompt`), `PreToolUse` and `PostToolUse` with another id, `SubagentStart` → still held, status still `NeedsYou`.
- `TestPreToolUseAfterThePrompt`: `Hold` first, then `PreToolUse` (id `t1`, same command), then `PostToolUse` (id `t1`) → held after the first, dropped after the second.
- `TestTwoPromptsShowTheOldestFirst`: after answering the first, the second shows and the status stays `NeedsYou`.
- `TestHoldGivesUp`: with `AskWait: 50*time.Millisecond` → `""`; with a cancelled context → `""`; in both `Ask == nil` afterwards and status stays `NeedsYou`.
- `TestInterruptInTheTranscriptDropsThePrompt`: transcript ending in `[Request interrupted by user for tool use]` and `check` → `""`, status `Done`.
- `TestHoldDoesNotWaitForASubagentOrAnUnshowableCommand`: returns `""` within 1 s, status `NeedsYou`, `Ask == nil`.
- `TestPromptsAreNotSaved`: with `Options.Board` set, while held, the board file does not contain the command or `"ask"`.

- [ ] **Step 4: Run, expect FAIL** — `go test ./internal/sessions/`

- [ ] **Step 5: Implement `ask.go` and the hooks into `status.go`**

`track` gains `asks []*waiting` (id, command, folder, tool call id, buffered `chan Decision` of size 1) and `bash map[string]string` (open Bash tool call id → command, from `PreToolUse`, cleared where `openTools` is). A prompt takes the newest open id with its command; if none yet, the next matching `PreToolUse` gives it. A single `release(t, w, d)` under `s.mu` removes it and sends once. After `apply`, a track with prompts is forced back to `NeedsYou` with the oldest prompt's detail. `check` releases all on interrupt or pane gone; `endOwned` releases all. `save` clears `Ask` before marshalling.

- [ ] **Step 6: Run, expect PASS** — `go test ./internal/sessions/ -race -count=3`

- [ ] **Step 7: Commit** — `Sessions: hold a permission prompt until the owner answers`

---

### Task 3: `console hook --wait` and the socket's `/ask`

**Files:**
- Modify: `internal/local/local.go`, `cmd/console/main.go` (`runHook`), `internal/testkit/testkit.go` (set `sessions.Options.Home` to its temp home; expose `Console.Sessions` and `Console.StopSocket()`)
- Test: `internal/local/local_test.go`, `internal/server/hooks_test.go`
- Create: `internal/sessions/testdata/hooks/10-permission-subagent.json` (copy of `04-permission.json` plus `"agent_id": "a1"`)

**Interfaces:**
- Consumes: `Hold` from Task 2.
- Produces:
  - `local.Hooks` gains `Hold(ctx context.Context, pane, tmux string, raw []byte) (sessions.Decision, error)`.
  - `POST /ask`, body `local.Event`: `200 {"decision":"allow"|"deny"}`, or `204` for no decision.
  - `func Ask(socket, pane, tmux string, event []byte, timeout time.Duration) (sessions.Decision, error)` — returns `""` with an error for anything but a clean 200 holding exactly `allow` or `deny`; `""`, nil for 204.

- [ ] **Step 1: Write the failing tests in `local_test.go`**

`rec` gets a `Hold` that returns a scripted decision or blocks on `ctx`.
- `TestAskReturnsTheDecision`: allow, deny, none.
- `TestAskRefusesAnythingElse`: a raw handler on the socket answering `200 {"decision":"maybe"}`, `200 junk`, `500` → `""` and an error.
- `TestAskGivesUp`: nothing listening → error at once; a blocking `Hold` with timeout 100 ms → error.
- `TestAHookThatGoesAwayEndsTheHold`: after `Ask` times out, `rec.Hold`'s ctx is done within 1 s.

- [ ] **Step 2: Run, expect FAIL; implement `/ask` and `Ask`**

The handler must read the whole body (`io.ReadAll`, then `json.Unmarshal`): Go cancels `r.Context()` on disconnect only once the body is consumed.

- [ ] **Step 3: Run, expect PASS** — `go test ./internal/local/`

- [ ] **Step 4: Write the failing tests in `hooks_test.go`** (real binary, real socket)

`startWaitHook(t, bin, socket, attended string, stdin []byte)` starts `console hook --wait` with `CONSOLE_HOOK_SOCKET`, `CLAUDE_CODE_SESSION_ATTENDED=attended`, and returns a function that waits for exit and gives stdout.
- `TestWaitHookPrintsTheOwnersDecision`: poll the board until the row has `ask`, call `Answer` through the testkit's Supervisor (expose it as `testkit.Console.Sessions`), assert stdout equals exactly
  `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}` + newline, and for deny
  `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"Denied from the Console by the owner."}}}` + newline.
- `TestWaitHookDoesNotWait`: `attended` `""` and `"0"` with `04-permission.json`, and `"1"` with `10-permission-subagent.json`: exits within 3 s, prints nothing, board shows `needs_you` without `ask`.
- `TestWaitHookIsSilentWhenTheConsoleIsOff`: dead socket → exits 0 at once, prints nothing. Bad JSON → same.
- `TestWaitHookIsSilentWhenTheConsoleStops`: while held, cancel the socket server (add `testkit.Console.StopSocket()`) → exits 0, prints nothing.
- `TestHookIsSilentWhateverHappens` stays unchanged and still passes.

- [ ] **Step 5: Run, expect FAIL; implement**

`runHook` gains `--wait`. With it: read stdin (limit `local.MaxEvent`); if attended is `1`, the JSON parses, `hook_event_name` is `PermissionRequest` and `agent_id` is empty → `local.Ask(..., 595*time.Second)` and print on a decision; otherwise `local.Send` as now. Exit 0 always. Update the function's comment.

- [ ] **Step 6: Run, expect PASS** — `make test`

- [ ] **Step 7: Mutation check** — (a) make `Ask` treat any 200 as allow: `TestAskRefusesAnythingElse` must fail. (b) make `runHook` skip the attended check: `TestWaitHookDoesNotWait` must fail. Revert both and re-run `make test`.

- [ ] **Step 8: Commit** — `console hook --wait: ask the Console, print only the owner's answer`

---

### Task 4: The answer endpoint

**Files:**
- Modify: `internal/server/server.go`
- Test: `internal/server/answer_test.go` (create)

**Interfaces:**
- Consumes: `Answer`, `ErrGone`.
- Produces: `POST /api/sessions/answer` with `{"id":"…","ask":"…","decision":"allow"|"deny"}` → `200 SessionList`; `409` with reason `That prompt was already answered or timed out.`; `400` for any other decision or bad JSON.

- [ ] **Step 1: Write the failing tests**

- `TestAnswerFromThePhone`: held hook (Task 3 helper) → POST allow as `testkit.Phone` → 200, row `working`, detail `Sent Allow from the Console`, hook stdout has `"allow"`.
- `TestSecondAnswerIs409`: Phone then Laptop, same `ask` → 200 then 409; the hook printed the first one only.
- `TestAnswerRefuses`: decision `"always"` → 400, prompt still held; unknown `ask` → 409; a device not on the allow-list → refused like every endpoint; `Origin: https://evil.example` → 403.

- [ ] **Step 2: Run, expect FAIL; implement `answerSession`; run, expect PASS** — `go test ./internal/server/`

- [ ] **Step 3: Commit** — `API: answer a waiting permission prompt`

---

### Task 5: Deny and Allow on the Sessions row

**Files:**
- Create: `web/src/ask.tsx`
- Modify: `web/src/sessions.tsx` (`Session`, `SessionRow`), `web/src/nav.ts` (`Sheet`), `web/src/main.tsx`, `web/src/ui/ui.css`, `docs/design/DESIGN.md` (the new row block)
- Test: `web/e2e/sessions.spec.ts`

**Interfaces:**
- Consumes: `session.ask?: { id: string; command: string; folder: string }`, `POST /api/sessions/answer`.
- Produces: `AskBlock({ x, title, answer })`, `useAnswer(sessionId)`, `AllowSheet({ open, id, ask })`; nav sheet `{ s: 'allow'; id: string; ask: string }`.

- [ ] **Step 1: Run `ui-consistency:finding-patterns`** for the session row, `.btn`, the End session sheet and the monospace block, and follow `ui-consistency:implementing`. Starting points: `EndSessionSheet` (busy, error, `useResetOnReopen`), `ResumeButton` (spinner), `.row-text`, `.mono`.

- [ ] **Step 2: Write the failing e2e tests** (both projects)

`waitHook(id)` spawns `console hook --wait` with `04-permission.json` and `CLAUDE_CODE_SESSION_ATTENDED=1`, returning a promise of its stdout.
- `Deny answers a waiting session from the board`: the Needs you row shows `Asks to run in ~/dev/projects/app:` and `touch made-by-claude.txt`; click `Deny` → stdout contains `"deny"`; the row moves to Working with `Sent Deny from the Console`.
- `Allow asks first`: click `Allow` → dialog `Allow this command?` shows the command and the folder; close it → hook still running; open again, click `Allow` → stdout contains `"allow"`.
- `the sheet never allows a different prompt`: open the sheet, drop the prompt (`hook(id,'07-stop.json')`), start a new `waitHook` → the open sheet shows `That prompt was already answered or timed out.`, its Allow is disabled, and the new hook is still running.
- `a command too long to show has no buttons`: event with a 601-character command → row has no `Deny`/`Allow`, says `Answer in the terminal on the Host.`

Kill any still-running hook processes in `afterEach`.

- [ ] **Step 3: Run, expect FAIL** — `make e2e`

- [ ] **Step 4: Implement**

The block sits outside `.row-main` (a button cannot hold buttons): label, the command in a wrapped monospace block (`white-space: pre-wrap; overflow-wrap: anywhere`, never cut), then `Deny` and `Allow` right-aligned. Both disabled when offline, while busy, and for 500 ms after a new `ask.id` appears. A 409's reason shows with `FieldError` under the row even after the block is gone. `Answer in the terminal on the Host.` shows when `status === 'needs_you' && !x.owned && !x.ask`.

- [ ] **Step 5: Run, expect PASS** — `make test && make e2e`. Known flake: desktop "Scrollback stays where a drag of the scrollbar left it".

- [ ] **Step 6: Run `ui-consistency:verifying`** with a checker agent and one planted fault, and a 393 px screenshot of the row and the sheet.

- [ ] **Step 7: Commit** — `Sessions board: Deny or Allow a waiting command`

---

### Task 6: Documents, install and the real check

**Files:**
- Modify: `docs/adr/0006-claude-code-runs-inside-the-console.md`, `docs/adr/0003-nothing-a-wrong-tap-cannot-undo.md`, `.scratch/console/SPEC.md` ("Session status (hooks)" and the Hooks testing bullet), `docs/runbook.md`, `.scratch/console/issues/23-allow-or-deny-from-the-phone.md`

- [ ] **Step 1: Amend the documents** as listed in the spec's "Documents to change with the code". Issue 23: tick what is done; notification buttons wait for issue 17.
- [ ] **Step 2: Commit** — `Docs: Allow or Deny from the Phone`
- [ ] **Step 3: Ask the owner, then install** — `scripts/setup-host.sh </dev/null`. It rewrites `~/.claude/settings.json` once (backup made). Check the `PermissionRequest` entry has `--wait`.
- [ ] **Step 4: Check by hand with the owner**, in a new Console session and a new Ghostty session (sessions already running keep the old hook): the buttons appear (this proves `CLAUDE_CODE_SESSION_ATTENDED=1` on the real launch path); Deny; Allow; answer in the terminal first and see the buttons go.
- [ ] **Step 5: Write in the runbook only what was seen.** Commit.
