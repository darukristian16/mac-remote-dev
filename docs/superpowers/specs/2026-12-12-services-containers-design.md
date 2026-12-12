# Services: containers (issue 07)

The screens follow the approved phone prototype. The owner approved the two changes marked (owner).

## Approaches

1. **Follow `docker events`, read state with `docker inspect`** (chosen): events say why, inspect
   says what.
2. Poll only: cannot tell a requested stop from a crash, and misses a crash that is restarted at once.
3. Judge by exit code: a normal `docker stop` often leaves 137 or 143.

## Measured (OrbStack, Docker 29.8.2)

- `docker stop`: kill(15), kill(9), stop, die(137). `docker kill`: kill(9), die.
- `docker kill -s HUP` sends a kill event and the container keeps running.
- Docker keeps 256 events; health checks fill them in under a minute.
- A restart policy has a crashed container running again within about a tenth of a second after it
  has been up a while.

## Rules

- **Asked to stop:** since its last start, a `stop` event, or a `kill` with signal 9, 15, 2 or the
  container's own stop signal. Order with `die` is not relied on. The exit code never decides for a
  death the Console saw, except that 0 is not a crash.
- **Crashed:** died unasked with a failing code, or restarting. One Docker restarted at once shows
  Crashed for 10 s.
- **Not seen ending:** exit 0, 137, 143 is Stopped; other codes are `Exited (n)`, with no notification.
- Why each container ended is kept in `services.json` next to the config.
- A notification when a container becomes Crashed or Unhealthy, again only after a minute of being well.
- **Restart all** (owner): only containers that are up, of a Compose project. One-time jobs that
  ended, well or badly, are not run again.
- A Console action finishes even if the page goes away.

## Kept from the prototype, unlike other screens

The status shape leads each row; Restart is the primary button on a crashed row; Stop and Start sit
in the status card; Stop answers with a toast and Undo, with no confirmation (ADR 0003).

## Later

Logs (08), dev servers (09), Previews (10), swipe actions (18), Home cards (16).
