# Mac Remote Dev

Turning the always-on Mac mini into the single place where development happens, reached from a Windows laptop and an Android phone over Tailscale, without remote-desktop streaming.

## Language

### Machines

**Host**:
The always-on Mac mini where all code, tools and Claude sessions live and run.
_Avoid_: server, Mac, desktop, remote machine

**Laptop**:
The Windows laptop the owner uses for every kind of work, including real coding.
_Avoid_: desktop, desktop laptop, PC

**Phone**:
The owner's Android phone, used for check-and-steer and occasional light edits.
_Avoid_: mobile, device

**Owner**:
The single person who uses the system. There are no other users.
_Avoid_: user, admin, team

### The system

**Console**:
The one part we build: a service on the Host plus the web page the Phone and Laptop open to run Claude sessions and manage Projects, Services, files and the Host itself.
_Avoid_: app, dashboard, panel, client

**Project**:
A folder on the Host in which Claude sessions run. Every repo in `~/dev/projects/` is one by default; any other folder under `~`, or `~` itself, becomes one when the owner chooses it.
_Avoid_: repo, workspace, directory

**Menu bar item**:
The Console's icon in the Host's macOS menu bar, from which the owner turns the Console on or off and sees what it is using. It runs apart from the Console so it stays when the Console is off.
_Avoid_: tray icon, status item, menu bar app

**Console off**:
The state in which the Console and everything it started (the Claude sessions it started, dev servers, running Quick commands, its Previews) are stopped and stay stopped, across reboots, until the owner turns it on.
_Avoid_: paused, disabled, sleeping

**Pinned project**:
A Project the owner keeps at hand: listed first on Projects and shown on Home. Pinning starts and keeps nothing running.
_Avoid_: favourite, starred, always-on project

**Service**:
A long-running program on the Host the owner cares about: a container (grouped by its Compose project) or a dev server declared for a Project.
_Avoid_: process, app, daemon

**Preview**:
A Service's web port published over HTTPS on the tailnet, reachable from the Laptop and Phone only, for as long as the owner keeps it open.
_Avoid_: tunnel, share, port forward

**Quick command**:
A saved, one-tap command belonging to a Project, whose output the owner reads in the Console.
_Avoid_: shortcut, script, macro

### Kinds of work

**Claude session**:
One Claude Code conversation on the Host, tied to a Project, that the owner steers. It runs as the real `claude` CLI; the Console runs it in a tmux session of its own, or sees it through hooks when it was started elsewhere (Ghostty, Termius). A Project can have several.
_Avoid_: agent, chat, task, job

**Session status**:
Where a Claude session stands, in four words: **Working** (Claude is acting), **Needs you** (a permission prompt or a question is waiting), **Done** (Claude finished and waits for the next prompt), **Failed** (the turn ended on an error). A session that is no longer running is **Ended** and can be resumed.
_Avoid_: state, idle, busy, blocked

**Sessions board**:
The Console's Sessions tab: every Claude session on the Host grouped by Session status, Needs you first.
_Avoid_: dashboard, task list, queue

**Terminal screen**:
The Console screen that shows one Claude session as a terminal (one the Console started, or one running in the owner's own tmux), with a key bar and a composer for typing on the Phone. It is for Claude, never a bare shell or another pane: it ends when Claude does. In the owner's tmux, Claude's exit hook ends it at once and a check every 0.2 s is the backstop, so a shell Claude was typed into can receive keys for up to about 0.2 s after a Claude that was killed or crashed, and another pane can show for as long after the owner splits Claude's window or swaps another window into its place (after a plain split the new pane is the active one, so what the Phone types in that time can go into it).
_Avoid_: console (that is the whole product), shell, web terminal

**Check-and-steer**:
Seeing what a Claude session or service is doing and nudging it: reading output, answering prompts, approving, restarting, reading logs.
_Avoid_: monitoring, babysitting

**Light edit**:
A small, direct change made by the owner without Claude: a few lines, one command, a commit.
_Avoid_: quick fix, hotfix

**Real coding**:
An extended session of the owner editing code themselves in a full editor. Laptop only.
_Avoid_: deep work, dev session
