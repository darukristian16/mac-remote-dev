# 06: Menu bar item and Console off

**What to build:** A pilot-light icon in the Host's menu bar (template icons in `docs/design/assets/`, menu as in DESIGN.md) shows whether the Console is on and what it is using. The owner turns the Console off from it: the Console stops everything it started (the Claude sessions it started, so far) and its launchd agent stays unloaded, across reboots, until the owner turns it on again (ADR 0005). It runs as a second mode of the same executable under its own launchd agent.

**Blocked by:** 02, 04

**Status:** ready-for-agent

- [ ] The menu shows On/Off, a usage line (memory, Claude sessions, dev servers, Previews), Turn Console Off/On, Open Console, Start at login, Quit menu bar item
- [ ] Turning off asks once when something is running and lists what will stop, naming the Claude sessions that will end
- [ ] Turn off: the Console shuts down cleanly, stopping only what it started; Docker containers, foreign tmux sessions and Claude sessions started in Ghostty or Termius are untouched; the agent stays unloaded after a reboot
- [x] Turn on: the Console starts; the sessions it ended show as Ended with Resume (once 22 exists)
- [x] The Console's local status for the menu is reachable only from the Host, not over the tailnet
- [ ] The setup script (02) installs the second launchd agent
- [ ] API-seam tests with fake `launchctl` and `tmux` cover off, on, persistence and leaving foreign tmux sessions alone; the native menu is checked by hand

Progress (2026-12-10): off and on work from the command line (`console off|on|status`, PR #20), checked on the Host and Phone except staying off after a reboot. The menu, its confirmation and the second agent are still to do.

Spec: `.scratch/console/SPEC.md`.
