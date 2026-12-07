---
title: Console v1
labels: [ready-for-agent]
status: open
---

# Console v1

Read first: `GLOSSARY.md` (every term below is used as defined there), `docs/adr/0001` to `0005`, `docs/prototypes/phone-layout.md` (approved layout, navigation, gestures and screen states) and `docs/design/DESIGN.md` (look and feel). This spec does not repeat them.

## Problem Statement

The owner has made the Host (an always-on Mac mini) their single development machine and reaches it from a Windows Laptop and an Android Phone. Today the only way in is Parsec, which streams the Host's full desktop. On the Phone that desktop is too small to read and too fiddly to tap, so the jobs the owner actually does from the Phone (check-and-steer, light edits) are slow and error-prone. Nothing keeps Claude sessions reachable when the owner is away, nothing tells them when a Service crashes or the disk fills up, and every disconnect or reboot risks losing whatever was running.

## Solution

Replace Parsec with tools made for each job, and build only the missing piece, the **Console**:

- Claude sessions are steered from the Claude Android app and claude.ai/code through Claude Code Remote Control. The Console never shows Claude conversations; it keeps each Project's Remote Control server running when the owner wants it.
- Real coding on the Laptop happens in Windows VS Code over Remote-SSH to the Host. The shell on the Phone is Termius with mosh into tmux.
- The **Console** is one Go executable on the Host, started at login by launchd, that joins the tailnet as its own device `console` through tsnet. It serves a TypeScript single-page app (embedded in the executable) plus a JSON API with live server-sent-event streams, and only the Laptop and Phone may reach it. It manages Projects and their Remote Control, Services and Previews, files and git, Quick commands and Host health, and sends push notifications for four events.
- A **Menu bar item** on the Host turns the Console on or off and shows what it is using. Console off stops the Console and everything it started, freeing its resources, and stays off until turned on (ADR 0005).
- The Host's own setup (tmux, mosh, Remote Login, Screen Sharing, the Tailscale access rule, the launchd agent) is a re-runnable script plus a runbook in the repo, so the Host can be rebuilt from scratch.
- Parsec is uninstalled. macOS Screen Sharing over Tailscale remains as the emergency way in.

The first usable slice is: the Console under launchd on tsnet, listing Projects with Remote Control Start/Stop/Pin, opened from the Phone.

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
10. As the owner, I want a crashed Service on Home with Restart and Logs buttons, so that I can recover it in one tap.
11. As the owner, I want "disk nearly full" on Home linking to Host health, so that I notice before builds start failing.
12. As the owner, I want "Tailscale signed out" on Home, so that I find out before I lose access.
13. As the owner, I want a finished Quick command on Home with its outcome in words ("41 passed, 1 failed") and a link to its output, so that I do not have to watch long commands.
14. As the owner, I want to dismiss a Home item, or clear them all, so that Home only shows what is still open.
15. As the owner, I want my Pinned projects, other running Projects, recent Quick commands and earlier items on Home below what needs me, so that Home is also my overview.
16. As the owner, I want "All quiet" when nothing needs me, so that an empty Home reads as good news.
17. As the owner, I want the number of unread items as a badge on the Home tab, so that I see it from any screen.
18. As the owner, I want a Host health pill in Home's header showing the pilot light, so that I can see the Host is alive and open its details in one tap.

### Projects and Remote Control

19. As the owner, I want every repo in `~/dev/projects/` listed as a Project automatically, so that I never maintain a list by hand.
20. As the owner, I want to make any other folder under `~`, including `~` itself, a Project by choosing "Start Claude here" on it, so that I can run Claude anywhere on the Host.
21. As the owner, I want to hide a Project from the list, so that repos I do not work in stay out of my way.
22. As the owner, I want to search Projects by name, so that I can find one among many on a small screen.
23. As the owner, I want Pinned projects listed first, so that the ones I live in are always at the top.
24. As the owner, I want a Remote Control switch on every Project row, so that I can start or stop it without opening the Project.
25. As the owner, I want starting Remote Control to make the Project's Claude sessions appear in the Claude app, so that I can steer them from my Phone straight away.
26. As the owner, I want a Pinned project's Remote Control to be restarted if it stops and to come back after a reboot, so that my main Projects are always reachable.
27. As the owner, I want a Project's Remote Control to run only while I have it started if the Project is not pinned, so that the Claude app is not cluttered with idle Projects.
28. As the owner, I want to choose per Project whether new Claude sessions start in the Project's folder or in a new git worktree, so that parallel sessions do not trip over each other when I want isolation.
29. As the owner, I want "Open in Claude app" on a Project whose Remote Control is running, so that I can jump straight to its sessions.
30. As the owner, I want to see why Remote Control failed to start (for example a folder that has never been trusted, or not being logged in), so that I can fix it instead of guessing.
31. As the owner, I want a Project screen showing its Remote Control, Pin, spawn mode, Quick commands, Services, git and a link into Files, so that everything about one Project is in one place.

### Services and Previews

32. As the owner, I want containers grouped by their Compose project, so that a stack like `backend` is one entry I can expand.
33. As the owner, I want every Service to show its status as a shape and a word (Running, Unhealthy, Crashed, Stopped), so that I can read it at a glance, in sunlight and regardless of colour vision.
34. As the owner, I want to restart, stop and start a single container, so that I can fix one part of a stack.
35. As the owner, I want "Restart all" on a Compose group, so that I can bounce a whole stack in one tap.
36. As the owner, I want an inline Restart button on a crashed Service row, so that recovery does not need a drill-down.
37. As the owner, I want to declare dev servers per Project (name, command, port) and have the Console run them in tmux, so that the Console always knows how to start, stop and restart them.
38. As the owner, I want to follow a Service's live logs, tailing as new lines arrive, with a jump-to-latest button when I scroll up, so that I can watch what it is doing.
39. As the owner, I want to switch on a Preview for a Service's web port, so that I can open the app it serves from my Laptop or Phone over HTTPS even when it only listens on localhost.
40. As the owner, I want a Preview to be reachable only from my Laptop and Phone and to stay open until I switch it off, so that it never becomes a public link.
41. As the owner, I want an action that fails to show the reason inline with a way to the logs, so that I know what to do next.
42. As the owner, I want Undo on Stop, so that a wrong tap on my Phone costs nothing.

### Files and git

43. As the owner, I want to browse every folder under `~` with breadcrumbs, so that nothing on the Host is out of reach from my Phone.
44. As the owner, I want to view text files with syntax highlighting, so that I can read code comfortably on my Phone.
45. As the owner, I want to edit a text file and save it, so that I can make a light edit without a laptop.
46. As the owner, I want to create files and folders and rename them, so that small housekeeping does not need a shell.
47. As the owner, I want deleting to move things to the macOS Trash with Undo, never delete permanently, so that a wrong tap never loses work.
48. As the owner, I want to see a Project's git status and diff, so that I know what changed before committing.
49. As the owner, I want to commit with a message and push, with a confirmation before the push, so that I can ship a light edit from my Phone, knowing a push is the only thing I cannot undo.
50. As the owner, I want no reset, force-push or branch delete in the Console, so that it cannot destroy history.
51. As the owner, I want an empty folder to say so, so that I do not wonder whether it is still loading.

### Quick commands

52. As the owner, I want to save Quick commands per Project (name and command), so that frequent commands are one tap away.
53. As the owner, I want a Quick command's output to stream live and stay readable afterwards, so that I can follow it or come back to it.
54. As the owner, I want some Quick commands marked "confirm before running" (such as a production deploy), so that a dangerous command never runs from a stray tap.
55. As the owner, I want recent Quick command runs with their outcome on Home, so that I can find a result I did not wait for.
56. As the owner, I want no free-form shell in the Console, so that the most dangerous thing it could expose does not exist; Termius is my shell.

### Host health

57. As the owner, I want disk use, CPU, memory and uptime on a Host health screen, so that I can spot a struggling Host.
58. As the owner, I want Tailscale's state and whether I am logged in shown on Host health, so that I can tell whether remote access is at risk.

### Notifications

59. As the owner, I want a push notification on my Phone when a Service crashes or becomes unhealthy, so that I hear about it without opening the Console.
60. As the owner, I want a push notification when a Quick command finishes, so that I can walk away from long commands.
61. As the owner, I want a push notification when the disk is nearly full, so that I can free space in time.
62. As the owner, I want a push notification when Tailscale signs out, so that I can fix access before I need it.
63. As the owner, I want tapping a notification to open the matching screen in the Console, so that I land where I can act.
64. As the owner, I want Claude-session notifications to keep coming from the Claude app, not the Console, so that I do not get each one twice.

### Feel on the Phone

65. As the owner, I want every screen's main action in a bottom bar within my thumb's reach, with tap targets of at least 48px, so that I can use the Console one-handed.
66. As the owner, I want to swipe a row left for its two most-used actions (Projects: Pin, Claude; Services: Logs, Restart; Files: Rename, Trash), so that common actions are fast.
67. As the owner, I want pull-to-refresh on the four root screens and drag-down to close sheets, so that the Console feels like a phone app.
68. As the owner, I want every gesture to have a tap equivalent, so that nothing depends on a gesture working.
69. As the owner, I want Android Back to close the open sheet or go back one screen within the current tab, so that Back behaves as I expect.
70. As the owner, I want each tab to keep its own place in its drill-down, so that switching tabs does not lose where I was.
71. As the owner, I want skeleton rows while loading and a spinner on every action in progress, so that I always know something is happening.
72. As the owner, I want status changes to pulse once and then hold still, and no decorative motion, so that movement always means "look here".
73. As the owner, I want motion turned off when my phone's "reduce motion" setting is on, so that the Console respects my accessibility settings.

### Host setup and recovery

74. As the owner, I want one re-runnable setup script that installs tmux and mosh, enables Remote Login and Screen Sharing, installs the Console's launchd agent and prepares the default tmux session, so that the Host can be rebuilt from scratch.
75. As the owner, I want the setup script to change nothing when run a second time, so that I can run it whenever I am unsure.
76. As the owner, I want a runbook covering the steps a script cannot do (Tailscale access rule, enabling Serve and HTTPS certificates, installing the Console app on the Phone, Termius and VS Code Remote-SSH setup, uninstalling Parsec), so that nothing about the setup lives only in my head.
77. As the owner, I want macOS Screen Sharing over Tailscale as the emergency way in, so that a permission prompt after an update can never lock me out.

### Menu bar item (on the Host)

78. As the owner, I want a pilot-light icon in the Host's menu bar showing whether the Console is on or off, so that I can see its state at a glance when I sit at the Mac mini.
79. As the owner, I want to turn the Console off from the menu bar, stopping it and everything it started (Remote Control servers, dev servers, running Quick commands, its Previews), so that it frees the Host's resources when I need them.
80. As the owner, I want to be told what will stop before the Console turns off, so that I do not end a Claude session by accident.
81. As the owner, I want my Docker containers and my own tmux sessions left alone when the Console turns off, so that switching it off never takes down my stacks.
82. As the owner, I want the Console to stay off after a reboot, Pinned projects included, until I turn it on, so that my choice holds.
83. As the owner, I want to turn the Console back on from the menu bar and have Pinned projects come back, so that resuming is one click.
84. As the owner, I want the menu to show what the Console is using (memory, Remote Control servers, dev servers, Previews), so that I know whether turning it off is worth it.
85. As the owner, I want "Open Console" in the menu, so that I can open it on the Host itself.
86. As the owner, I want the menu bar item to start at login and to be quittable on its own without touching the Console, so that it stays out of the way.

### Laptop

87. As the owner, I want Windows VS Code connected to the Host over Remote-SSH, so that I do real coding with my own editor at full speed.
88. As the owner, I want the Console beside VS Code on the Laptop for Services, Previews and Quick commands, so that I do not need a terminal for routine operations.

## Implementation Decisions

### Shape

- **One Go executable** (ADR 0002) containing: the tsnet node `console`, the HTTP API, the embedded SPA build, the Project/Remote Control supervisor, the Service watcher, the notifier and the config store. Started by a launchd user agent at login; the Host auto-logs in after a reboot (FileVault off, auto-login on), so the agent returns without help.
- **Front end:** a TypeScript SPA (ADR 0004), built to static files and embedded in the executable. Fonts (IBM Plex Sans 400/600, Plex Mono 400/600) and Lucide icons are bundled; their OFL and ISC licence texts ship with it. Tokens and rules come from `docs/design/DESIGN.md`; components use the tokens, never raw colour values.
- **API:** JSON over HTTPS for actions and reads; server-sent events for everything live (Home, Service status, logs, Quick command output, Host health). Every action in the approved prototype is one endpoint. Every mutating action returns either the new state or an error with a human-readable reason and, where relevant, a pointer to logs.

### Host access through one seam

- The Console touches the Host only through **external programs and the filesystem**: `docker` (containers, Compose groups, logs, health), `tmux` (dev servers, default session), `claude remote-control` (one process per running Project), `launchctl`, `tailscale` (Previews via `serve`, status) and `git`, plus direct filesystem access for Files. The path of each program is configuration, so tests and the Host differ only in which programs are configured.
- **Caller identity** comes from tsnet's who-is lookup behind one small resolver that returns the calling device. The allow-list holds the Laptop and the Phone; anything else gets 403. The Tailscale access rule (only Laptop and Phone may reach `console`) is the outer layer; the resolver is the inner one.

### Projects and Remote Control

- A Project is identified by its absolute path. The list is: every git repo directly under `~/dev/projects/`, plus folders the owner added, minus hidden ones. `~` itself is a valid Project.
- Remote Control per Project is a supervised process (`claude remote-control` run in the Project's folder inside its tmux window, with the spawn mode the owner chose: same folder or worktree). States: stopped, starting, running, failed (with reason). Pinned projects are started when the Console starts and restarted with backoff if they exit; unpinned ones run until the owner stops them and are not restarted.
- A Remote Control failure reason is taken from the process's output (for example an untrusted folder, or not logged in) and shown verbatim enough to act on.

### Process environment (verify first)

- A launchd agent gets a minimal environment: a short PATH, no TTY and none of the owner's shell setup (mise lives in the interactive shell config). Programs the Console starts inherit that, including the Claude sessions that Remote Control spawns, so their tools could miss node, pnpm or php.
- Decision to verify in the first slice: run each Project's Remote Control, each dev server and each Quick command **inside a tmux window** started with the owner's interactive shell. That gives a TTY, the owner's full environment, and lets the owner attach from Termius when something misbehaves. Acceptance check: a Claude session started through the Console's Remote Control can run `node -v` and `git` in its Bash tool.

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

- Web Push from the Console to the installed app on the Phone, for exactly four events: a Service became Crashed or Unhealthy, a Quick command finished, the disk passed the "nearly full" threshold, Tailscale signed out. Each notification deep-links to the matching screen. The same events become Home items. The Console's push keys are generated on first start and kept with the config.

### Menu bar item

- The same executable runs in a second mode as the Menu bar item, started by its own launchd agent at login, so it outlives the Console (ADR 0005). It is a macOS status item using the template icons in `docs/design/assets/` and the menu described in `docs/design/DESIGN.md`.
- It controls the Console through launchd: on = Console agent loaded and running; off = Console asked to shut down cleanly, then its agent unloaded and kept unloaded across reboots. The on/off choice is stored with the Console config.
- On a clean shutdown the Console stops everything it started (Remote Control tmux windows, dev server windows, running Quick commands, the `serve` ports it created) and only those. It never stops Docker containers or tmux sessions it did not create.
- The Console exposes a small local status for the Menu bar item (running or not, memory in use, counts of Remote Control servers, dev servers and Previews), reachable only from the Host itself, not over the tailnet.

### Host setup

- A re-runnable, idempotent setup script plus a runbook in the repo cover: tmux and mosh, Remote Login, Screen Sharing, the default tmux session, building and installing the Console executable and its two launchd agents (Console and Menu bar item). The runbook covers the manual steps: the tsnet node's first login (an auth key or approving the login URL in the agent's log), a persistent state folder for the node (never a temp folder), disabling key expiry for `console` (or tagging it) so it does not silently drop off the tailnet, the Tailscale access rule for both `console` and the Host, enabling Serve and HTTPS certificates, Phone settings (Private DNS and Chrome Secure DNS off, so MagicDNS names resolve), installing the app on the Phone, Termius with mosh, VS Code Remote-SSH, and finally uninstalling Parsec.

### First slice (build this before anything else)

Console executable under launchd, joined to the tailnet as `console` (first login, persistent state, no key expiry), Remote Control running in tmux with the owner's environment (the `node -v` check passes), caller allow-list enforced, the SPA shell with the four tabs, the Projects tab listing Projects with the Remote Control switch, Pin and the Project screen's Remote Control section, and supervision of Pinned projects across a Host reboot. Opened and installed on the Phone.

## Testing Decisions

- **A good test exercises external behaviour only:** what the owner sees through the API or the page, and which commands the Console ran on the Host. It never inspects internal structs, goroutines or private functions, so the code behind the seam can be rewritten freely.
- **Main seam: the HTTP API, in process.** Go tests start the Console's HTTP handler without tsnet and call the API as the Phone would. Behind it:
  - **Files and git** use real temporary home folders and real temporary git repos.
  - **docker, tmux, claude remote-control, launchctl and tailscale** are replaced by small fake programs configured in their place. Each fake records the arguments it received and plays a scripted result (running, unhealthy, crashed with exit 1, a Remote Control process that exits immediately, an untrusted folder, a slow start). Assertions check the API's responses and SSE events, and which command lines the fakes received.
  - **Caller identity** is injected through the resolver: Laptop and Phone are allowed, an unknown device gets 403 on every endpoint.
- **Second seam: the page.** Playwright end-to-end tests run against the built executable with the same fakes. They cover what only a browser shows: the four tabs and per-tab stacks, Android-style Back, swipe-left row actions with their tap equivalents, pull-to-refresh, drag-to-close sheets, the screen states (Host unreachable, loading, action failed, all quiet, empty folder, no search results), status shapes and words, and reduced motion.
- **Menu bar item:** its on/off logic is tested through the same seam (fake `launchctl` records load/unload; the Console's local status endpoint); the native menu itself is checked by hand.
- **Clean shutdown:** an API-seam test turns the Console off with Remote Control, a dev server, a running Quick command and a Preview active, and asserts each was stopped while containers and foreign tmux sessions were not.
- **Modules covered:** Projects and Remote Control supervision (including Pinned restart and backoff), Services and Previews, Files (including the `~` boundary and Trash/Undo), git, Quick commands (including confirm-before-running), Host health, Home and notifications (event → Home item → push), config persistence, caller allow-list.
- **Prior art:** none in this repo yet; the prototype's mock state on branch `prototype/phone-layout` lists the scenarios each screen must handle and is the reference for the fakes' scripted results.
- **Manual checks, in the runbook, not automated:** installing and using the app on the real Phone (gestures, Back, push notifications, the icon); rebooting the Host and confirming the Console and Pinned projects' Remote Control return; running the setup script twice and confirming the second run changes nothing; the status check from `docs/design/research-2026-12-07.md` (dark, light, simulated deuteranomaly).

## Out of Scope

- Showing, relaying or replacing Claude conversations: that is the Claude app's job (ADR 0001).
- A web shell or terminal in the Console (ADR 0003).
- Permanent deletion and destructive git (reset, force-push, branch delete) (ADR 0003).
- Real coding in the Console: the Laptop uses VS Code Remote-SSH.
- Users other than the owner, accounts, passwords or roles.
- Reaching the Console from outside the tailnet (no public internet, no Funnel).
- Tracking processes the Console did not start, other than Docker containers.
- Turning the Console back on from the Phone: while it is off it is unreachable by design; turning it on needs the Host (menu bar, or Screen Sharing).
- Remote desktop: Parsec is retired; macOS Screen Sharing is the emergency path, configured but not built.
- A native Android app.

## Further Notes

- The Phone needs Android Private DNS and Chrome Secure DNS turned off, or MagicDNS names do not resolve (found while testing the prototype). This belongs in the runbook.
- The prototype is published at `https://my-mac-mini.tail1234.ts.net:47643` through `tailscale serve`; switch it off with `tailscale serve --https=47643 off` once the real Console exists, and remove the `../mac-remote-dev-proto` worktree. Port 443 and 8443 are taken by OrbStack on the Host.
- Remote Control requires a Claude subscription login on the Host and a folder that has been trusted at least once; the Console surfaces both failures rather than working around them.
- The tailnet today holds only the Host, the Laptop and the Phone; the access rule still matters for devices added later.
