# 02: Host setup script and runbook

**What to build:** The Host can be prepared, and rebuilt, by one re-runnable script plus a runbook. The script installs tmux and mosh, enables Remote Login and Screen Sharing, prepares the default tmux session, builds the Console and installs its launchd agent so it starts at login. The runbook covers what a script cannot: the tsnet first login, key expiry, the Tailscale access rule, Serve/HTTPS certificates, and the Phone's DNS settings.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Running the script on the Host installs and enables everything listed; running it a second time changes nothing and says so
- [ ] The Console runs as a launchd agent and is back after a Host reboot (manual check, recorded in the runbook)
- [ ] The runbook covers: the `console` node's first login (auth key or approving the URL in the agent log), its persistent state folder, disabling key expiry or tagging the node, the access rule allowing only Laptop and Phone to `console` and to the Host's ports, enabling Serve and HTTPS certificates, and turning off Android Private DNS and Chrome Secure DNS on the Phone
- [ ] The runbook lists Termius with mosh and VS Code Remote-SSH setup for the Phone and Laptop

Spec: `.scratch/console/SPEC.md`.
