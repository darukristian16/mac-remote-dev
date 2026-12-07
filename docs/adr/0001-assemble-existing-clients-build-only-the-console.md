# Assemble existing clients, build only the Console

**Status:** partly superseded by ADR 0006 (2026-12-07): Claude sessions now run inside the Console in a terminal; Remote Control and the Claude app are no longer used. VS Code Remote-SSH on the Laptop and Termius on the Phone stand.

Claude sessions are steered through Claude Code's Remote Control in the Claude Android app and claude.ai/code, real coding happens in Windows VS Code over Remote-SSH, and shell access is Termius/mosh into tmux. We build only the Console, which covers what those tools leave out: managing Remote Control per project, services, files, host health and quick commands. A fully custom client (our own Claude session UI on top of headless Claude Code) was rejected: it would rebuild the hardest part, which Anthropic already ships and maintains, to gain only visual consistency.

## Consequences

- The Console never renders or relays Claude conversations. If a feature request needs that, it belongs in the Claude app, not here.
- We depend on Remote Control's behaviour: one server per directory, which stops when its process stops. Keeping those servers alive is the Console's job.
