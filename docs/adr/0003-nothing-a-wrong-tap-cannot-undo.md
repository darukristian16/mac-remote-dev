# Nothing a wrong tap cannot undo

The Console deliberately offers no free-form web shell, never deletes permanently (deletion moves to the macOS Trash), and exposes no destructive git operations (reset, force-push, branch delete); a git push is the only action it cannot undo. These are not missing features: Termius into tmux on the Phone and VS Code on the Laptop already provide a full shell, and anyone who reaches the Console acts as the owner, so its surface is kept to actions that are safe to perform with a thumb. Quick commands that are dangerous (such as a production deploy) are marked to ask for confirmation before they run.

## Amendment (2026-12-07, ADR 0006)

The Console now has a terminal screen, for Claude sessions only: each window runs `claude` with `exec`, so quitting Claude closes the window and never leaves a bare shell prompt. This is not a safety boundary: Claude's Bash tool and its `!` prefix run any command, so whoever reaches the terminal can do anything the owner can. The protection is reach (the tailnet access rule, the device allow-list, a WebSocket Origin check), the same as for every other endpoint. The rest of this ADR stands for the Console's own buttons: no permanent delete, no destructive git, confirmation before a push and before dangerous Quick commands. Ending a Claude session asks for confirmation.

## Amendment (2026-12-10, issue 23)

The board can answer Claude's permission prompt for a Bash command. A command that has run cannot be undone, so **Allow** asks for a confirmation: a sheet showing the folder and the whole command. **Deny** is one tap: it runs nothing.
