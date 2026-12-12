---
title: Console v1
labels: [ready-for-agent]
status: open
---

# Console v1

Read first: `GLOSSARY.md` (every term below is used as defined there), `docs/adr/0001` to `0006` (0006 supersedes 0001's Remote Control choice), `docs/prototypes/phone-layout.md` (approved layout, navigation, gestures and screen states) and `docs/design/DESIGN.md` (look and feel). This spec does not repeat them.

## Problem Statement

The owner has made the Host (an always-on Mac mini) their single development machine and reaches it from a Windows Laptop and an Android Phone. Today the only way in is Parsec, which streams the Host's full desktop. On the Phone that desktop is too small to read and too fiddly to tap, so the jobs the owner actually does from the Phone (check-and-steer, light edits) are slow and error-prone. Reaching Claude sessions through Remote Control would store their transcripts on Anthropic's servers and list them on claude.ai; nothing tells the owner when a Service crashes or the disk fills up, and every disconnect or reboot risks losing whatever was running.

## Solution

Replace Parsec with tools made for each job, and build only the missing piece, the **Console**:

- Claude sessions run inside the Console (ADR 0006): each is the real `claude` CLI in a tmux session of its own, shown on a Terminal screen with a key bar and composer, and every session on the Host appears on a Sessions board with its Session status, reported by Claude Code hooks. No Remote Control, no Claude app.
- Real coding on the Laptop happens in Windows VS Code over Remote-SSH to the Host. The shell on the Phone is Termius with mosh into tmux.
- The **Console** is one Go executable on the Host, started at login by launchd, that joins the tailnet as its own device `console` through tsnet. It serves a TypeScript single-page app (embedded in the executable) plus a JSON API with live server-sent-event streams, and only the Laptop and Phone may reach it. It runs Claude sessions and manages Projects, Services and Previews, files and git, Quick commands and Host health, and sends push notifications for seven events.
- A **Menu bar item** on the Host turns the Console on or off and shows what it is using. Console off stops the Console and everything it started, freeing its resources, and stays off until turned on (ADR 0005).
- The Host's own setup (tmux, mosh, Remote Login, Screen Sharing, the Tailscale access rule, the launchd agent, the Console's Claude Code hooks) is a re-runnable script plus a runbook in the repo, so the Host can be rebuilt from scratch.
- Parsec is uninstalled. macOS Screen Sharing over Tailscale remains as the emergency way in.

The first usable slice is: the Console under launchd on tsnet, listing Projects, starting a Claude session in one and using it on the Terminal screen from the Phone; then the Sessions board.

## User Stories

### Reaching the Console

1. As the owner, I want to open the Console from my Phone at a stable HTTPS address on my tailnet, so that I never need Parsec to check on the Host.
2. As the owner, I want to install the Console on my Phone's home screen as an app with the pilot-light icon, so that it opens full screen like a native app.
3. As the owner, I want the same Console in a browser tab on my Laptop, laid out with a sidebar, so that it sits next to VS Code without a separate design.
4. As the owner, I want only my Laptop and Phone to be able to reach the Console, so that another device on my tailnet can never act as me on the Host.
5. As the owner, I want no separate password for the Console, so that being on my own device on my own tailnet is enough.
6. As the owner, I want the Console to come back on its own after the Host reboots or loses power, so that "always on" stays true without me.
7. As the owner, I want a clear "Host unreachable" banner with controls disabled and the last known data still shown, so that I know the difference between "the Host is down" and "nothing is happening".
8. As the owner, I want the Console to follow my Phone's light or dark setting, with dark as the default, so that it matches the rest of my phone.

### Home (the inbox)

9. As the owner, I want Home to list what needs me, most urgent first, each with the one action that resolves it, so that one glance tells me whether I have to do anything.
10. As the owner, I want Claude sessions that need me at the top of Home with Open as their action, so that Home and the Sessions board never disagree about what is urgent.
11. As the owner, I want a crashed Service on Home with Restart and Logs buttons, so that I can recover it in one tap.
12. As the owner, I want "disk nearly full" on Home linking to Host health, so that I notice before builds start failing.
13. As the owner, I want "Tailscale signed out" on Home, so that I find out before I lose access.
14. As the owner, I want a finished Quick command on Home with its outcome in words ("41 passed, 1 failed") and a link to its output, so that I do not have to watch long commands.
15. As the owner, I want to dismiss a Home item, or clear them all, so that Home only shows what is still open.
16. As the owner, I want my Pinned projects, other running Projects, recent Quick commands and earlier items on Home below what needs me, so that Home is also my overview.
17. As the owner, I want "All quiet" when nothing needs me, so that an empty Home reads as good news.
18. As the owner, I want the number of unread items as a badge on the Home tab, so that I see it from any screen.
19. As the owner, I want a Host health pill in Home's header showing the pilot light, so that I can see the Host is alive and open its details in one tap.

### Projects

20. As the owner, I want every repo in `~/dev/projects/` listed as a Project automatically, so that I never maintain a list by hand.
21. As the owner, I want to make any other folder under `~`, including `~` itself, a Project by choosing "Start Claude here" on it, so that I can run Claude anywhere on the Host.
22. As the owner, I want to hide a Project from the list, so that repos I do not work in stay out of my way.
23. As the owner, I want to search Projects by name, so that I can find one among many on a small screen.
24. As the owner, I want Pinned projects listed first and on Home, so that the ones I live in are always at hand.
25. As the owner, I want each Project row to show how many Claude sessions run in it and whether one needs me, so that I see activity without opening it.
26. As the owner, I want a Project screen showing its Claude sessions, Pin, Quick commands, Services, git and a link into Files, so that everything about one Project is in one place.

### Claude sessions

27. As the owner, I want to start a new Claude session in a Project, in its folder or in a new git worktree, so that parallel sessions do not trip over each other when I want isolation.
28. As the owner, I want several Claude sessions per Project, so that I can run separate tasks side by side.
29. As the owner, I want a Sessions tab listing every Claude session on the Host grouped by Session status, Needs you first, so that one glance tells me which session wants me.
30. As the owner, I want each session on the board to show its Project, Session status as a shape and a word, mode (for example plan or auto), what it is doing or its last message, and how long ago it changed, so that I know its progress without opening it.
31. As the owner, I want sessions I started in Ghostty or Termius to appear on the board too, so that the board is the whole picture.
32. As the owner, I want to open a Console-started session on a Terminal screen running the real Claude Code, so that every Claude Code feature (slash commands, plan mode, permission prompts, subagents) works as on the Host.
33. As the owner, I want a key bar on the Phone with Esc, Tab, Shift+Tab, Ctrl+C, arrows, Enter, `/` and `@`, so that I can drive Claude Code without a hardware keyboard.
34. As the owner, I want a native text field to compose a message, with dictation, that sends to the session or only inserts the text, so that typing on the Phone is reliable.
35. As the owner, I want to scroll back through a session's output comfortably on the Phone, so that I can read what Claude did while I was away.
36. As the owner, I want to send a file or photo from my Phone to a session, landing on the Host with its path inserted, so that I can show Claude a screenshot.
37. As the owner, I want a session to keep running when I close the Console, lose signal or the Console restarts, so that work never depends on my connection.
38. As the owner, I want to attach to the same session from Termius or Ghostty, so that I can switch to a full terminal when I need one.
39. As the owner, I want to end a session with a confirmation, so that a wrong tap never ends one.
40. As the owner, I want my past sessions per Project with their first prompt and date, and Resume on each, so that I can continue earlier work, including after a reboot.
41. As the owner, I want sessions the Console starts to send no telemetry, error reports or feedback to Anthropic beyond what Claude needs to work, so that the Console keeps my work as private as Claude Code allows.
42. As the owner, I want a session's environment to be my login shell's (PATH, mise, node), so that Claude's tools find everything they find in Ghostty.
43. Later: as the owner, I want to Allow or Deny a Claude permission prompt from the board or its notification, so that I can unblock a session without opening it.

### Services and Previews

44. As the owner, I want containers grouped by their Compose project, so that a stack like `backend` is one entry I can expand.
45. As the owner, I want every Service to show its status as a shape and a word (Running, Unhealthy, Crashed, Stopped), so that I can read it at a glance, in sunlight and regardless of colour vision.
46. As the owner, I want to restart, stop and start a single container, so that I can fix one part of a stack.
47. As the owner, I want "Restart all" on a Compose group, so that I can bounce a whole stack in one tap.
48. As the owner, I want an inline Restart button on a crashed Service row, so that recovery does not need a drill-down.
49. As the owner, I want to declare dev servers per Project (name, command, port) and have the Console run them in tmux, so that the Console always knows how to start, stop and restart them.
50. As the owner, I want to follow a Service's live logs, tailing as new lines arrive, with a jump-to-latest button when I scroll up, so that I can watch what it is doing.
51. As the owner, I want to switch on a Preview for a Service's web port, so that I can open the app it serves from my Laptop or Phone over HTTPS even when it only listens on localhost.
52. As the owner, I want a Preview to be reachable only from my Laptop and Phone and to stay open until I switch it off, so that it never becomes a public link.
53. As the owner, I want an action that fails to show the reason inline with a way to the logs, so that I know what to do next.
54. As the owner, I want Undo on Stop, so that a wrong tap on my Phone costs nothing.

### Files and git

55. As the owner, I want to browse every folder under `~` with breadcrumbs, so that nothing on the Host is out of reach from my Phone.
56. As the owner, I want to view text files with syntax highlighting, so that I can read code comfortably on my Phone.
57. As the owner, I want to edit a text file and save it, so that I can make a light edit without a laptop.
58. As the owner, I want to create files and folders and rename them, so that small housekeeping does not need a shell.
59. As the owner, I want deleting to move things to the macOS Trash with Undo, never delete permanently, so that a wrong tap never loses work.
60. As the owner, I want to see a Project's git status and diff, so that I know what changed before committing.
61. As the owner, I want to commit with a message and push, with a confirmation before the push, so that I can ship a light edit from my Phone, knowing a push is the only thing I cannot undo.
62. As the owner, I want no reset, force-push or branch delete in the Console, so that it cannot destroy history.
63. As the owner, I want an empty folder to say so, so that I do not wonder whether it is still loading.

### Quick commands

64. As the owner, I want to save Quick commands per Project (name and command), so that frequent commands are one tap away.
65. As the owner, I want a Quick command's output to stream live and stay readable afterwards, so that I can follow it or come back to it.
66. As the owner, I want some Quick commands marked "confirm before running" (such as a production deploy), so that a dangerous command never runs from a stray tap.
67. As the owner, I want recent Quick command runs with their outcome on Home, so that I can find a result I did not wait for.
68. As the owner, I want no free-form shell in the Console, so that the most dangerous thing it could expose does not exist; Termius is my shell.

### Host health

69. As the owner, I want disk use, CPU, memory and uptime on a Host health screen, so that I can spot a struggling Host.
70. As the owner, I want Tailscale's state and whether I am logged in shown on Host health, so that I can tell whether remote access is at risk.

### Notifications

71. As the owner, I want a push notification when a Claude session needs me, finishes, or fails, so that I can walk away from long tasks.
72. As the owner, I want a push notification on my Phone when a Service crashes or becomes unhealthy, so that I hear about it without opening the Console.
73. As the owner, I want a push notification when a Quick command finishes, so that I can walk away from long commands.
74. As the owner, I want a push notification when the disk is nearly full, so that I can free space in time.
75. As the owner, I want a push notification when Tailscale signs out, so that I can fix access before I need it.
76. As the owner, I want tapping a notification to open the matching screen in the Console, so that I land where I can act.
77. As the owner, I want a session's notification replaced rather than stacked when it changes again, so that my notification shade shows only its latest state.

### Feel on the Phone

78. As the owner, I want every screen's main action in a bottom bar within my thumb's reach, with tap targets of at least 48px, so that I can use the Console one-handed.
79. As the owner, I want to swipe a row left for its two most-used actions (Projects: Pin, New session; Sessions: Open, End; Services: Logs, Restart; Files: Rename, Trash), so that common actions are fast.
80. As the owner, I want pull-to-refresh on the five root screens and drag-down to close sheets, so that the Console feels like a phone app.
81. As the owner, I want every gesture to have a tap equivalent, so that nothing depends on a gesture working.
82. As the owner, I want Android Back to close the open sheet or go back one screen within the current tab, so that Back behaves as I expect.
83. As the owner, I want each tab to keep its own place in its drill-down, so that switching tabs does not lose where I was.
84. As the owner, I want skeleton rows while loading and a spinner on every action in progress, so that I always know something is happening.
85. As the owner, I want status changes to pulse once and then hold still, and no decorative motion, so that movement always means "look here".
86. As the owner, I want motion turned off when my phone's "reduce motion" setting is on, so that the Console respects my accessibility settings.

### Host setup and recovery

87. As the owner, I want one re-runnable setup script that installs tmux and mosh, enables Remote Login and Screen Sharing, installs the Console's launchd agent, prepares the default tmux session and merges the Console's hooks into `~/.claude/settings.json` (with a backup), so that the Host can be rebuilt from scratch.
88. As the owner, I want the setup script to change nothing when run a second time, so that I can run it whenever I am unsure.
89. As the owner, I want a runbook covering the steps a script cannot do (Tailscale access rule, enabling Serve and HTTPS certificates, installing the Console app on the Phone, Termius and VS Code Remote-SSH setup, uninstalling Parsec), so that nothing about the setup lives only in my head.
90. As the owner, I want macOS Screen Sharing over Tailscale as the emergency way in, so that a permission prompt after an update can never lock me out.

### Menu bar item (on the Host)

91. As the owner, I want a pilot-light icon in the Host's menu bar showing whether the Console is on or off, so that I can see its state at a glance when I sit at the Mac mini.
92. As the owner, I want to turn the Console off from the menu bar, stopping it and everything it started (the Claude sessions it started, dev servers, running Quick commands, its Previews), so that it frees the Host's resources when I need them.
93. As the owner, I want to be told what will stop before the Console turns off, so that I do not end a Claude session by accident; sessions I started in Ghostty or Termius are left alone.
94. As the owner, I want my Docker containers and my own tmux sessions left alone when the Console turns off, so that switching it off never takes down my stacks.
95. As the owner, I want the Console to stay off after a reboot until I turn it on, so that my choice holds.
96. As the owner, I want to turn the Console back on from the menu bar, with ended sessions offered for Resume, so that resuming is one click.
97. As the owner, I want the menu to show what the Console is using (memory, Claude sessions, dev servers, Previews), so that I know whether turning it off is worth it.
98. As the owner, I want "Open Console" in the menu, so that I can open it on the Host itself.
99. As the owner, I want the menu bar item to start at login and to be quittable on its own without touching the Console, so that it stays out of the way.

### Laptop

100. As the owner, I want Windows VS Code connected to the Host over Remote-SSH, so that I do real coding with my own editor at full speed.
101. As the owner, I want the Console beside VS Code on the Laptop for Claude sessions, Services, Previews and Quick commands, so that I do not need a terminal for routine operations.

## Implementation Decisions

### Shape

- **One Go executable** (ADR 0002) containing: the tsnet node `console`, the HTTP API, the embedded SPA build, the Claude session supervisor, the hook receiver, the Service watcher, the notifier and the config store. Started by a launchd user agent at login; the Host auto-logs in after a reboot (FileVault off, auto-login on), so the agent returns without help.
- **Front end:** a TypeScript SPA (ADR 0004), built to static files and embedded in the executable. Fonts (IBM Plex Sans 400/600, Plex Mono 400/600) and Lucide icons are bundled; their OFL and ISC licence texts ship with it. Tokens and rules come from `docs/design/DESIGN.md`; components use the tokens, never raw colour values.
- **API:** JSON over HTTPS for actions and reads; server-sent events for everything live (Home, Sessions board, Service status, logs, Quick command output, Host health); one WebSocket per open Terminal screen. Every action in the approved prototype is one endpoint. Every mutating action returns either the new state or an error with a human-readable reason and, where relevant, a pointer to logs.

### Host access through one seam

- The Console touches the Host only through **external programs and the filesystem**: `docker` (containers, Compose groups, logs, health), `tmux` (dev servers, default session), `claude` (one per Console-started Claude session, inside tmux), `launchctl`, `tailscale` (Previews via `serve`, status), `git` and `ps` (the memory the Console is using), plus direct filesystem access for Files. The path of each program is configuration, so tests and the Host differ only in which programs are configured.
- **Caller identity** comes from tsnet's who-is lookup behind one small resolver that returns the calling device. The allow-list holds the Laptop, the Phone and the Host (for "Open Console" in the menu bar); anything else gets 403. The Tailscale access rule (only those three may reach `console`, the Host only on 443) is the outer layer; the resolver is the inner one.

### Projects

- A Project is identified by its absolute path. The list is: every git repo directly under `~/dev/projects/`, plus folders the owner added, minus hidden ones. `~` itself is a valid Project. Pinned projects list first and appear on Home; pinning starts nothing.

### Claude sessions

- A Console-started Claude session is a tmux session of its own (`tmux -u`, `remain-on-exit on`, status bar off), named `cs-<first 8 of its id>` and tagged with Claude's session id and the Project path. One tmux session per Claude session, not windows of a shared one: in a shared session every client follows the current window, so the Phone and the Laptop could not each look at a different Claude session. The Console starts Claude with `--session-id <uuid>` of its choosing, so the id it shows is the one in the transcript and the hooks. Its pane runs the owner's login shell with `exec claude …` (`$SHELL -i -l -c`), so quitting Claude ends the tmux session and there is never a bare shell (ADR 0003 amendment). Where it runs is chosen per session: the Project's folder, or a new git worktree (`claude --worktree console-<id>`). A start counts once Claude has stayed up 1.5 s; one that exits sooner is refused with its last lines as the reason.
- The environment of Console-started sessions adds `DISABLE_TELEMETRY=1`, `DISABLE_ERROR_REPORTING=1`, `DISABLE_FEEDBACK_COMMAND=1` and `CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1` (not `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, which also disables feature flags), and `LC_CTYPE=UTF-8` when the launchd environment has no locale.
- A Console restart adopts every tagged `cs-` tmux session it finds (the tmux server outlives the Console). After a Host reboot none exists: the sessions the Console knew show as Ended with Resume, which starts `claude --resume <claude session id>` in a new tmux session. Nothing resumes on its own.
- Ending a session (after a confirmation) sends Claude Escape and `/exit`, then closes its tmux session if it is still there after a few seconds.
- Past sessions per Project come from the transcripts in `~/.claude/projects/` (read only: date, first prompt, Claude session id). A transcript belongs to a Project by the `cwd` its entries record (the Project's folder or one of its worktrees), not by its folder's lossy name; only the start of each file is read, up to the first prompt. Resume runs `claude --resume <id>` (which keeps the session id and appends to the same transcript, checked against claude 2.1.339 on 2026-12-08) in that `cwd`, or in the Project's folder if a worktree is gone; it is refused while the session runs anywhere.
- Sessions started outside the Console (Ghostty, Termius) appear on the board through hooks; the Console can show their status and Resume them when ended, and, for a Claude session in tmux, attach a Terminal screen to it (amended 2026-12-12, issue 24; design in `docs/superpowers/specs/2026-12-12-open-sessions-started-elsewhere-design.md`). It does so through a view, a `cv-<first 8 of the id>` session on that pane's own tmux server, never across servers, whose one window is Claude's, linked to it (`link-window`; opening it starts no shell). The view is for Claude only: its pane must still run it, no prefix or key binding works in it, and it is tagged `@console-view`, the only sessions the Console ever removes. It closes at once when Claude's window closes or Claude's pane is joined to another window (the screen tries again if Claude is still in its pane); moving or swapping Claude's window leaves the view on it. It also closes at once when the view's session sends its exit hook (a `SessionEnd` with reason `prompt_input_exit` or `logout`, from the view's row or the row `/clear` led it to; not `/clear`, an in-session `/resume` or a nested `claude -p`), and otherwise within a 0.2 s check that it shows Claude's pane alone in its window, alive and not at a shell; a window with another pane is refused at Open too. After a split or a select-pane, the owner's other pane can show for up to about 0.2 s, and after a plain split (the new pane is the active one) what the Phone types or sends in that time can go into it; the screen then leaves the terminal with "Claude shares its window with other panes" and tries again. If Claude was typed at a shell prompt in tmux and is killed or crashes (no exit hook), that shell can receive keys for up to about 0.2 s; a session started with the `cc` alias has no shell behind Claude. Opening, closing and `console off` never end or rearrange the owner's sessions (if the owner kills their own session while a view is open, Claude runs on in the view until it goes, which `console off` or a restart then also does); once `console off` has succeeded the screen says "The Console turned off". A session outside tmux keeps its row and says to start it with the `cc` alias. It gets no Terminal screen.

### Session status (hooks)

- The setup script merges one hook entry per event into `~/.claude/settings.json` (backup first, only the Console's own entries, idempotent; the owner is asked before the first run). Every entry is a `command` hook running `<console executable> hook`, `async` with a short timeout, except `PermissionRequest`'s, which runs `<console executable> hook --wait`, not `async`, with a timeout of 600 s. The command form is chosen over `http` because it inherits `$TMUX_PANE`, which links a hook event to the Console's window (verify first).
- `console hook` reads the event JSON, adds `$TMUX_PANE`, sends both to the Console over its Host-only local endpoint (the one the Menu bar item uses, ADR 0005), prints nothing and exits 0 in every case, including when the Console is off. Printing nothing matters: output from a `PermissionRequest` hook can be read as a decision.
- `console hook --wait` answers a permission prompt from the board (issue 23; design in `docs/superpowers/specs/2026-12-10-allow-or-deny-from-the-phone-design.md`). It waits only if `CLAUDE_CODE_SESSION_ATTENDED` is `1` and the event has no `agent_id`; otherwise it reports the event as `console hook` does. The Console holds the prompt (590 s at most; the hook gives up at 595 s) and the session stays under Needs you with the command, its folder, **Deny** and **Allow** (Allow asks for confirmation). The hook prints a decision only when the owner gave one; anything else prints nothing, exit 0, and the terminal goes on asking. Buttons appear only for a `Bash` call with no input fields beyond `command`, `description`, `timeout` and `run_in_background`, at most 600 characters and 12 lines, with no control or invisible characters except newline and tab (the folder must be showable too). A held prompt is dropped, with no decision, when the hook goes away, the tool call finishes, the turn or session moves on (`Stop`, `StopFailure`, `UserPromptSubmit`, `SessionStart`, `SessionEnd`, or the fallbacks below), or the time runs out. Waiting prompts are kept in memory, never in `sessions.json`.
- Mapping to Session status: `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `SubagentStart` → Working; `PermissionRequest`, `Notification` with `permission_prompt` or `elicitation_dialog` → Needs you; `Stop` → Done (with `last_assistant_message`); `StopFailure` → Failed (with the error kind); `SessionStart` → Working or Done by `source`; `SessionEnd` → Ended. The `permission_mode` field on every event gives the mode.
- Gaps and fallbacks (checked against claude 2.1.337 on 2026-12-07): an interrupt (Esc) fires no event at all, and a killed `claude` fires no `SessionEnd`. The transcript covers both, never the screen: after an interrupt its last entry is `[Request interrupted by user…]` → Done; a working session with no tool running (every `PreToolUse` matched by a `PostToolUse`) that is silent for 60 s, transcript included → Done; a session outside the Console silent for 2 h → Ended, and one whose tmux pane is gone or back at a shell → Ended. The Console's own sessions are Ended when their tmux pane ends (their `SessionEnd` also fires on `/clear`, which keeps the pane and starts a new session id; events are matched to the Console's session by id, then by `$TMUX_PANE`). The board is kept in a file next to the config (`sessions.json`, written atomically on every change): after a Console restart every session is as it was, the Console's own coming back Ended until tmux shows them running; after a Host reboot (sessions last heard of before macOS `kern.boottime`) every session is Ended, with Resume.
- `async` hooks never hold Claude up, and their `timeout` is not enforced once they run in the background, so `console hook` (without `--wait`) stops itself after 1 s.

### Terminal screen

- xterm.js in the SPA, connected by a WebSocket to a `tmux attach` of the session's tmux session running in a pseudo-terminal on the Host (binary messages carry the bytes, a text message the size; close code 4000 when the session ended). The WebSocket is served only on `console` (tsnet), checks the caller with the same resolver as every endpoint, and refuses any Origin other than the Console's own.
- On the Phone: a key bar (Esc, Tab, Shift+Tab, Ctrl+C, ↑, ↓, ←, →, Enter, `/`, `@`) and a native text field as the composer (avoids mobile keyboard composition bugs in xterm.js; dictation works) with Send and Insert. Scrollback is readable through a reader view of the pane's history. Files and photos are uploaded to a Console-owned folder on the Host and their path is inserted.
- Several clients (Phone, Laptop, Ghostty) can attach to one window; tmux sizes the window to the most recent client.

### Process environment (verify first)

- A launchd agent gets a minimal environment: a short PATH, no TTY and none of the owner's shell setup (mise lives in the interactive shell config). Programs the Console starts inherit that, including Claude sessions, so their tools could miss node, pnpm or php.
- Decision (verified with issue 04's first build): run each Claude session, each dev server and each Quick command **inside a tmux window** started with the owner's interactive shell. That gives a TTY, the owner's full environment, and lets the owner attach from Termius when something misbehaves. Acceptance check: a Claude session started from the Console can run `node -v` and `git` in its Bash tool.

### Services

- Containers are discovered from Docker and grouped by their Compose project label. Status maps to the four statuses: running → Running (also while its health check is still `starting`); running with a failing health check → Unhealthy; **died without anyone having asked it to stop**, or restarting in a loop → Crashed; stopped on request, exited cleanly or created → Stopped.
- "Asked to stop" is read from Docker's event stream (a `stop` or `kill` event precedes the `die`), not from the exit code: containers that ignore SIGTERM exit 137 or 143 after a normal `docker stop`, and must not show Crashed or send a crash notification.
- Dev servers are declared per Project in the central config and run in their own tmux window; their status comes from the tmux pane's process. Dev servers started by hand are not tracked.
- A Preview publishes a Service's port with `tailscale serve` on its own HTTPS port of the Host's tailnet name, for as long as the owner keeps it on. It runs on the Host's own tailnet node, not on `console`, so the Tailscale access rule must also restrict the Host's ports to the Laptop and Phone. The Console adds and removes only the `serve` ports it created and never touches others (such as the prototype's 47643).

### Files and git

- Files are confined to `~`. Paths are resolved and checked to stay inside `~` after following symlinks. Text files only for viewing and editing; binary files show their size and type but are not opened.
- Delete moves to the macOS Trash and offers Undo. Rename and create never overwrite an existing path.
- git operations offered: status, diff, commit (staging all changes in the Project), push (after a confirmation). Nothing that rewrites or deletes history.

### Quick commands

- Declared per Project in the central config: name, command, optional "confirm before running". Run in the Project's folder in a tmux window with the owner's interactive shell (see Process environment), one at a time per Quick command. Output is streamed live, kept for the recent runs shown on Home, and the exit code decides the outcome wording.

### Config

- One central Console config on the Host (outside every repo): added Projects, hidden Projects, Pinned projects, spawn mode, dev servers, Quick commands, Preview state, notification subscriptions. Never written into a Project's repo. The Console writes it atomically.

### Notifications

- Web Push from the Console to the installed app on the Phone, for exactly seven events: a Claude session needs the owner, finished (Done) or failed; a Service became Crashed or Unhealthy; a Quick command finished; the disk passed the "nearly full" threshold; Tailscale signed out. A session's notifications share one tag, so a newer one replaces the older. Each notification deep-links to the matching screen. The same events become Home items. The Console's push keys are generated on first start and kept with the config.

### Menu bar item

- The same executable runs in a second mode as the Menu bar item, started by its own launchd agent at login, so it outlives the Console (ADR 0005). It is a macOS status item using the template icons in `docs/design/assets/` and the menu described in `docs/design/DESIGN.md`.
- It controls the Console through launchd: on = Console agent loaded and running; off = Console asked to shut down cleanly, then its agent unloaded and kept unloaded across reboots. The on/off choice is kept by launchd (off disables the agent), so it holds across reboots before any of the Console's code runs.
- On a clean shutdown the Console stops everything it started (its Claude session windows, dev server windows, running Quick commands, the `serve` ports it created) and only those. It never stops Docker containers or tmux sessions it did not create.
- The Console exposes a small local status for the Menu bar item (running or not, memory in use, counts of Claude sessions, dev servers and Previews; it also receives hook events from `console hook`), reachable only from the Host itself, not over the tailnet.

### Host setup

- A re-runnable, idempotent setup script plus a runbook in the repo cover: tmux and mosh, Remote Login, Screen Sharing, the default tmux session, building and installing the Console executable and its two launchd agents (Console and Menu bar item), and merging the Console's hooks into `~/.claude/settings.json`. The runbook covers the manual steps: the training opt-out at claude.ai/settings/data-privacy-controls, the tsnet node's first login (an auth key or approving the login URL in the agent's log), a persistent state folder for the node (never a temp folder), disabling key expiry for `console` (or tagging it) so it does not silently drop off the tailnet, the Tailscale access rule for both `console` and the Host, enabling Serve and HTTPS certificates, Phone settings (Private DNS and Chrome Secure DNS off, so MagicDNS names resolve), installing the app on the Phone, Termius with mosh, VS Code Remote-SSH, and finally uninstalling Parsec.

### First slice (build this before anything else)

Console executable under launchd, joined to the tailnet as `console`, caller allow-list enforced, the SPA shell, the Projects tab (done in 01–03), then: start a Claude session in a Project and use it on the Terminal screen from the Phone (the `node -v` check passes), then the Sessions board fed by hooks, including sessions started in Ghostty. Opened and installed on the Phone.

## Testing Decisions

- **A good test exercises external behaviour only:** what the owner sees through the API or the page, and which commands the Console ran on the Host. It never inspects internal structs, goroutines or private functions, so the code behind the seam can be rewritten freely.
- **Main seam: the HTTP API, in process.** Go tests start the Console's HTTP handler without tsnet and call the API as the Phone would. Behind it:
  - **Files and git** use real temporary home folders and real temporary git repos.
  - **docker, tmux, claude, launchctl and tailscale** are replaced by small fake programs configured in their place. Each fake records the arguments it received and plays a scripted result (running, unhealthy, crashed with exit 1, a `claude` that exits immediately, a slow start). Assertions check the API's responses and SSE events, and which command lines the fakes received.
  - **Hooks** are tested by running `console hook` with recorded event JSON on stdin: the Console's board changes as expected, the hook prints nothing and exits 0 for every event (including `PermissionRequest`) and when the Console is not running. `console hook --wait` prints the owner's Allow or Deny; it prints nothing and exits 0 when the Console is off or stops, or the input is not an event it can use, and does not wait when the run is unattended or the prompt is a subagent's.
- **Terminal** WebSocket tests attach to a real tmux window running a stand-in program: input reaches it, output comes back, a foreign Origin or unknown device is refused.
- **Caller identity** is injected through the resolver: Laptop and Phone are allowed, an unknown device gets 403 on every endpoint.
- **Second seam: the page.** Playwright end-to-end tests run against the built executable with the same fakes. They cover what only a browser shows: the five tabs and per-tab stacks, the Terminal screen's key bar and composer, Android-style Back, swipe-left row actions with their tap equivalents, pull-to-refresh, drag-to-close sheets, the screen states (Host unreachable, loading, action failed, all quiet, empty folder, no search results), status shapes and words, and reduced motion.
- **Menu bar item:** its on/off logic is tested through the same seam (fake `launchctl` records load/unload; the Console's local status endpoint); the native menu itself is checked by hand.
- **Clean shutdown:** an API-seam test turns the Console off with a Claude session, a dev server, a running Quick command and a Preview active, and asserts each was stopped while containers and foreign tmux sessions were not.
- **Modules covered:** Projects, Claude sessions (start, adopt after restart, end, Resume), session status from hooks (including the fallbacks), Services and Previews, Files (including the `~` boundary and Trash/Undo), git, Quick commands (including confirm-before-running), Host health, Home and notifications (event → Home item → push), config persistence, caller allow-list.
- **Prior art:** none in this repo yet; the prototype's mock state on branch `prototype/phone-layout` lists the scenarios each screen must handle and is the reference for the fakes' scripted results.
- **Manual checks, in the runbook, not automated:** installing and using the app on the real Phone (gestures, Back, push notifications, the icon); rebooting the Host and confirming the Console returns and ended sessions resume; using a session on the Phone's Terminal screen (key bar, composer, dictation, scrollback); running the setup script twice and confirming the second run changes nothing; the status check from `docs/design/research-2026-12-07.md` (dark, light, simulated deuteranomaly).

## Out of Scope

- Remote Control and the Claude app (ADR 0006).
- Our own chat UI for Claude sessions; Claude runs in a terminal (ADR 0006).
- A bare shell in the Console: the Terminal screen only runs Claude (ADR 0003 amendment).
- Permanent deletion and destructive git (reset, force-push, branch delete) (ADR 0003).
- Real coding in the Console: the Laptop uses VS Code Remote-SSH.
- Users other than the owner, accounts, passwords or roles.
- Reaching the Console from outside the tailnet (no public internet, no Funnel).
- Tracking processes the Console did not start, other than Docker containers and Claude sessions (through hooks).
- Turning the Console back on from the Phone: while it is off it is unreachable by design; turning it on needs the Host (menu bar, or Screen Sharing).
- Remote desktop: Parsec is retired; macOS Screen Sharing is the emergency path, configured but not built.
- A native Android app.

## Further Notes

- The Phone needs Android Private DNS and Chrome Secure DNS turned off, or MagicDNS names do not resolve (found while testing the prototype). This belongs in the runbook.
- The prototype is published at `https://my-mac-mini.tail1234.ts.net:47643` through `tailscale serve`; switch it off with `tailscale serve --https=47643 off` once the real Console exists, and remove the `../mac-remote-dev-proto` worktree. Port 443 and 8443 are taken by OrbStack on the Host.
- Claude Code needs a subscription login on the Host and asks once per folder whether to trust it; both prompts appear on the Terminal screen, where the owner answers them.
- Even without Remote Control, prompts and model output go to Anthropic's API (that is where the model runs); retention follows the account's data-usage settings.
- The tailnet today holds only the Host, the Laptop and the Phone; the access rule still matters for devices added later.
