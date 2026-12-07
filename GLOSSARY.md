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
The one part we build: a service on the Host plus the web page the Phone and Laptop open to manage Projects, Services, files and the Host itself.
_Avoid_: app, dashboard, panel, client

**Project**:
A folder on the Host in which Claude sessions run. Every repo in `~/dev/projects/` is one by default; any other folder under `~`, or `~` itself, becomes one when the owner chooses it.
_Avoid_: repo, workspace, directory

**Menu bar item**:
The Console's icon in the Host's macOS menu bar, from which the owner turns the Console on or off and sees what it is using. It runs apart from the Console so it stays when the Console is off.
_Avoid_: tray icon, status item, menu bar app

**Console off**:
The state in which the Console and everything it started (Remote Control servers, dev servers, running Quick commands, its Previews) are stopped and stay stopped, across reboots, until the owner turns it on.
_Avoid_: paused, disabled, sleeping

**Pinned project**:
A Project whose Remote Control server the Host keeps running, including after a reboot. Other Projects run Remote Control only while the owner has started it.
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
One running Claude Code conversation on the Host, tied to a project directory, that the owner steers.
_Avoid_: agent, chat, task, job

**Check-and-steer**:
Seeing what a Claude session or service is doing and nudging it: reading output, answering prompts, approving, restarting, reading logs.
_Avoid_: monitoring, babysitting

**Light edit**:
A small, direct change made by the owner without Claude: a few lines, one command, a commit.
_Avoid_: quick fix, hotfix

**Real coding**:
An extended session of the owner editing code themselves in a full editor. Laptop only.
_Avoid_: deep work, dev session
