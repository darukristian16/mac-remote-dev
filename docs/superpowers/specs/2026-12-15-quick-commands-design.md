# Quick commands (issue 14)

## What the owner sees
- On a Project's screen: a Quick commands section (one tile per command; a shield marks one that asks first), Add and Edit, and Recent runs below it.
- A Run screen: the command, its state (Running, Done, Failed · exit 3, Stopped, Interrupted), the output as it is written, and Run again, or Stop while it runs. Stop asks first; so does a command saved as "Ask first", showing what it will run.
- Deleting a command offers Undo. A finished run is pushed once (not one the owner stopped); tapping it opens the run under its Project.

## How it works
- Commands are saved in the central config (version 4: `quick`, by Project path). A command has an id that survives a rename; a run starts by id, and the command line is always the saved one.
- A run is a tmux session `cq-<id8>` (tagged `@console-run`) on a placeholder, set to stay after its command ends, with its output piped by `pipe-pane` to a file in `~/Library/Caches/Console/runs`, then respawned as `$SHELL -i -l -c <command>` in the Project's folder. Measured with tmux 3.8: the pipe survives the respawn, the output arrives with `\r\n`, `pane_dead_status` is the exit code, a kill shows as `pane_dead_signal`.
- The pipe is a perl one-liner, not `head` or `dd`, which hold output back until the end; it stops at 5 MiB. `#` in the command is doubled, since tmux expands it.
- The Console polls tmux every 500 ms: a dead pane settles the run by its exit code (and is pushed); a missing session is Interrupted (also what a reboot leaves). The last 20 runs are kept in `runs.json` with their output files.
- Output is streamed as server-sent events from the file, as text: colours, cursor moves and titles removed, `\r\n` a newline, a lone `\r` kept so the page overwrites the line. The id of each event is the byte offset, so a reconnect goes on from there.
- One run per command at a time (409 names the run going). A command saved as "Ask first" is refused unless the request says `confirmed` (the page shows the command first).
- Console off: the live Console stops runs first (then the sessions, and lets runs start again if a session would not end); `console off` from a terminal finds them in tmux by prefix and tag. The menu counts them and names them in its question.

## Not done
- A command's output past 5 MiB is left out without a note.
- Home items for finished runs, and "41 passed, 1 failed" wording, are issue 16.
- A command is one line in the editor (the API accepts more).
