# The Menu bar item runs outside the Console, and "off" frees everything

The owner can turn the Console off from an icon in the Host's menu bar to free its resources. The Menu bar item is the same executable started in a separate mode by its own login agent, not part of the Console process: if it lived inside the Console, turning the Console off would also remove the only switch that turns it back on. Console off stops the Console and everything it started (the Claude sessions it started, dev servers, running Quick commands, its Previews), because freeing resources is the point; it leaves Docker containers and the owner's own tmux sessions alone, since the Console does not own them. Off persists across reboots until the owner turns the Console on again. Claude sessions started outside the Console (in Ghostty or Termius) are left alone.

## Consequences

- Every feature that starts something on the Host must also stop it when the Console turns off. Each ticket that adds such a thing carries that as an acceptance criterion.
- While the Console is off, the Phone cannot tell "off" from "Host down": it sees "Host unreachable". Turning it back on needs the Host itself (the menu bar, or Screen Sharing in an emergency).
