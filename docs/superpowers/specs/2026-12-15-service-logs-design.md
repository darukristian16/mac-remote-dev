# Service logs (issue 08)

The screen follows the approved phone prototype: a Logs box on the container's screen with a
"↓ Live" button.

## Approaches

1. **One server-sent-event stream per open screen, running `docker logs --follow`** (chosen): nothing
   runs when nobody reads.
2. Keep a buffer of every container's log in the Console: memory and `docker logs` processes all day
   for something rarely read.
3. Poll `docker logs --since`: late, and a process every second.

## Measured (OrbStack, Docker 29.8.2)

- `docker logs --follow` ends on its own when the container stops.
- `--since <a line's time>` gives that line again.
- Container stderr comes out on the command's stderr; Docker's own errors there have no timestamp.
- Colour codes are common in the Host's logs; the longest line seen was about 2 KB.

## Behaviour

- `GET /api/services/{id}/logs`, only for a listed container and the Console's own page.
- One pipe for stdout and stderr keeps their order. A line without a timestamp is Docker's message.
- Each batch carries the last line's time as the event id, so the browser's reconnect goes on from
  there; lines at or before it are dropped.
- Lines are plain text: terminal sequences and control characters removed, cut at 8 KB, sent every
  100 ms at most. More than 1500 in that time and the oldest are dropped, with a line saying how many.
- The page renders them as text only and follows until the owner scrolls up. It keeps 1500, and up to
  4500 while the owner reads further up, so the text does not slide.
- Log lines are never written to the Console's log or sent in a notification.
