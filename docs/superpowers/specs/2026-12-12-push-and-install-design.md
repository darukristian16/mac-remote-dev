# Install on the Phone, and notifications for Claude sessions (issue 17, first part)

The owner asked for this to be built without questions; the choices below are Claude's.

## Scope

Built now: installing the Console as an app, and Web Push for a Claude session that Needs you, is
Done or has Failed. Issue 17 is blocked by 16, which needs 07, 14 and 15; the Sessions events need
none of them, so they go first. The other four events (Service, Quick command, disk, Tailscale) come
with those issues and call the same sender.

## Approaches

1. **Send from the hook events** (chosen): the Supervisor reports an event as it applies a hook.
2. Compare the board before and after each change: every SessionStart shows as Done, so starting,
   resuming or `/clear` would notify.
3. A push library instead of the standard library: a new dependency for about 150 lines that have a
   published test example (RFC 8291 appendix A).

## Behaviour

- **Needs you:** when a session enters Needs you. **Done:** on Claude's `Stop` only, so Esc and the
  idle fallback stay quiet. **Failed:** on `StopFailure`. A Console restart sends nothing, and neither
  does an unattended run. Measured with claude 2.1.346: hooks of `claude -p` get
  `CLAUDE_CODE_SESSION_ATTENDED=0`, also when it is started from a session that has `1`; an
  interactive session's get `1`.
- Title `<project> · Needs you`, body the row's line (cut at 180 characters). One notification per
  session: a newer one replaces the older.
- A notification is sent even while the Console is open on that device. An open terminal connection
  cannot tell a watched screen from a Phone in a pocket.
- Tapping opens the session's Terminal screen, or the Sessions tab when the session cannot open.
- No Allow or Deny buttons on the notification yet.
- Turned on per device: Host screen → This device → Notifications, with a test button.

## Keys and privacy

- `push.json` next to `config.json`, mode 0600: the Console's push key and the subscriptions. A
  separate file, so the config's version does not change.
- Payloads are encrypted to the browser (RFC 8291); the push service cannot read them.
- Only https endpoints of known push services are accepted, redirects are not followed, and
  endpoints are never logged.
- The key's contact is `mailto:console@example.com`, not the owner's address.

## Service worker

`/sw.js` shows notifications and opens the screen. It has no fetch handler and caches nothing, so the
Unreachable banner and new builds behave as before.

## Not checked by tests

Delivery through the real push service, installing, and Android Back after opening from a
notification (history added without a tap may be skipped): the Phone check.
