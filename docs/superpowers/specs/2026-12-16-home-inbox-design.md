# Home inbox (issue 16)

## What the owner sees
- **Needs you · N**, most urgent first: a Claude session that needs you or failed (Open), a crashed or unhealthy Service (Restart, Logs), a nearly full disk (Open Host health), Tailscale signed out (Details), a finished Quick command (See output, with the last line it printed). Each card but a session's has Dismiss; Clear all dismisses them together.
- Below: Pinned projects, Also running (other Projects with a session going), Recent Quick commands (the last 3 runs), Earlier (the last 4 dismissed or over). **All quiet** when no card is open. The Home tab's badge is the number of cards.

## How it works
- The items live on the Host (`inbox.json`, atomic, kept to 50), so dismissing on one device dismisses on all; the page reads `/api/inbox` and follows the `inbox` stream event. The newest answer wins on the page.
- A **Claude session** card is not stored: it is read from the Sessions board and goes when the session moves on.
- **Conditions** (a Service Crashed or Unhealthy, the disk past 85%, Tailscale signed out) are followed by the watchers' own change callbacks, not by their one-off events: a card exists while the condition holds, so a Console that starts with one already there has the card (and no push). When it clears the card is Read and moves to Earlier. Dismissing a card does not bring it back while the condition holds, and the cap never drops such a card.
- A condition that returns within 10 minutes of clearing reopens its card (unread, at the top) instead of making another, so a container that keeps crashing is one card that comes and goes.
- A **Quick command** that ends on its own is an item that stays until dismissed; one the owner stopped is not.
- Tailscale *stopped* has no card (only the pill says it); signed out has.

## Not done
- A card clears when the disk falls to 85% (the warning's own line), not at the 80% the push re-arms at.
- The Claude session card has no Dismiss.
