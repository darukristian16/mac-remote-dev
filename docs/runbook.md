# Host runbook

How to prepare the Host from scratch, or rebuild it. `scripts/setup-host.sh` does everything a script can do. This runbook covers the rest: the steps that need a web page, a password prompt or another device.

The names below are examples. Replace them with yours:

| Example | What it is |
|---|---|
| `my-mac-mini` | the Host's machine name on the tailnet |
| `my-laptop`, `my-phone` | the Laptop's and Phone's machine names |
| `tail1234` | your tailnet's DNS name (`<name>.tail1234.ts.net`) |
| `100.64.0.1` … `100.64.0.4` | the tailnet IPs of the Host, `console`, the Laptop and the Phone |

Order on a fresh Host: section 1 (before the script), 2 (the script), 3 (first login), 4 (key expiry), 5 (access rule), 6 (HTTPS), then the devices (7 to 9) and the checks (10).

## 1. Before the script

- macOS user account with **automatic login** (System Settings > Users & Groups > Automatically log in as) and **FileVault off**. The Console is a login agent: after a reboot it comes back only once the owner's session starts, and with FileVault on the Host would wait at the unlock screen. The script checks both and warns, but does not change them.
- [Homebrew](https://brew.sh) and `mise` (`brew install mise`).
- The Tailscale app, logged in to your tailnet, with the Host's machine name set (here `my-mac-mini`).
- This repo cloned on the Host.

## 2. Run the setup script

In Terminal on the Host (not over a non-interactive SSH session: it may ask for your password):

```sh
scripts/setup-host.sh --allow my-laptop,my-phone
```

`--allow` takes the tailnet machine names that may use the Console. Every other device gets 403. Later runs keep the names already installed, so plain `scripts/setup-host.sh` is enough. Pass `--allow` again only to change them.

What it does, each step only if needed:

| Step | Result |
|---|---|
| tmux, mosh | installed with Homebrew |
| Remote Login | on (SSH, port 22); needs sudo |
| Screen Sharing | on (VNC, port 5900), the emergency way in; needs sudo |
| FileVault, automatic login | checked only |
| Default tmux session | session `main` started |
| Console | built (`make build`), installed to `~/Library/Application Support/Console/bin/console` |
| State folder | `~/Library/Application Support/Console/tsnet`, the `console` node's identity on the tailnet |
| Launch agent | `~/Library/LaunchAgents/io.github.darukristian16.console.plist`, loaded so the Console runs now and at every login, restarted if it exits |
| Claude Code hooks | the Console's hooks merged into `~/.claude/settings.json` (asked the first time; backup next to it); see §9 |
| Uploads folder | `~/Library/Caches/Console/uploads` made (0700) and marked trusted in `~/.claude.json` (asked the first time; backup next to it), so Claude does not ask to trust each session's uploads folder; see §10 |

Each line says `ok` (already so) or `changed`. A run that finds everything in place ends with **"Nothing changed: the Host was already set up."** Run it again whenever you are unsure, or after pulling new code: it rebuilds and restarts the Console only if the executable changed.

If Remote Login or Screen Sharing stays off (newer macOS versions can refuse the command line), turn it on in System Settings > General > Sharing and run the script again.

The script refuses to start the agent while a Console started by hand uses the same state folder: two processes on one tailnet identity fight. Stop the other one first (`kill <pid>`, as the message says).

Logs: `~/Library/Logs/Console/console.log`. The agent's state: `launchctl print gui/$(id -u)/io.github.darukristian16.console`.

The Console config, `~/Library/Application Support/Console/config.json` (next to the state folder), holds the owner's choices: added and hidden Projects for now. The Console creates it on the first change and writes it atomically; it is never inside a Project. If it cannot be read, the Console keeps running, says why on the Projects tab and in the log, and never overwrites it: fix or move the file, then restart the agent (`launchctl kickstart -k gui/$(id -u)/io.github.darukristian16.console`).

To remove the agent:

```sh
launchctl bootout gui/$(id -u)/io.github.darukristian16.console
rm ~/Library/LaunchAgents/io.github.darukristian16.console.plist
```

## 3. First login of the `console` node

The Console joins the tailnet as its own device, `console`, through tsnet. Its identity lives in the state folder. Keep that folder: if it is lost, `console` needs a new login and gets a new tailnet IP, so the access rule in section 5 must be updated. Never point `--state-dir` at a temporary folder. The Console refuses one.

On the first start the state folder is empty and the node must be logged in. Pick one way:

- **Approve the login URL.** Watch the log and open the URL it prints in a browser logged in to your tailnet:

  ```sh
  tail -f ~/Library/Logs/Console/console.log
  # ... To start this tsnet server, restart with TS_AUTHKEY set, or go to: https://login.tailscale.com/a/...
  ```

  Then wait for `serving https://console.tail1234.ts.net`.

- **Use an auth key.** Create a one-off key (admin console > Settings > Keys). Before running the script, start the Console by hand once with the key, wait for the `serving` line, then stop it with Ctrl-C:

  ```sh
  TS_AUTHKEY=tskey-auth-... "$HOME/Library/Application Support/Console/bin/console" \
    --state-dir "$HOME/Library/Application Support/Console/tsnet" --allow my-laptop,my-phone
  ```

  Never put the key in the launch agent. It is needed only once.

If an old `console` machine is still in the admin console (for example after the state folder was lost), the new node registers as `console-1`. Remove the old machine, then rename the new one to `console`.

## 4. Key expiry

Tailscale node keys expire, by default after 180 days. When `console`'s key expires, it silently drops off the tailnet. In the admin console > Machines > `console` > ⋯, choose **Disable key expiry**.

The alternative is to tag the node (tagged nodes do not expire). That needs a `tagOwners` entry and the access rule written against the tag instead of the IP.

## 5. Access rule

Only the Laptop and the Phone may reach `console` and the Host. That includes the Host's own ports (SSH, Screen Sharing, mosh, and the Previews that `tailscale serve` publishes on the Host's node). The Host may reach the Laptop, the Phone, itself, and `console`'s web port only, for **Open Console** in the menu bar. The Console has its own allow-list (`--allow`) as a second check, which therefore names the Host too: `scripts/setup-host.sh --allow my-laptop,my-phone,my-mac-mini`.

In the admin console > Access controls, with your devices' tailnet IPs:

```json
{
  "hosts": {
    "mac-mini": "100.64.0.1",
    "console":  "100.64.0.2",
    "laptop":   "100.64.0.3",
    "phone":    "100.64.0.4"
  },
  "grants": [
    { "src": ["laptop", "phone"], "dst": ["*"], "ip": ["*"] },
    { "src": ["mac-mini"], "dst": ["laptop", "phone", "mac-mini"], "ip": ["*"] },
    { "src": ["mac-mini"], "dst": ["console"], "ip": ["tcp:443"] }
  ],
  "tests": [
    { "src": "laptop", "accept": ["console:443", "mac-mini:22", "mac-mini:5900"] },
    { "src": "phone",  "accept": ["console:443", "mac-mini:22"] },
    { "src": "mac-mini", "accept": ["console:443"] }
  ]
}
```

`"ip": ["*"]` also covers mosh, which uses UDP ports 60000 to 61000 on the Host. The `tests` run when you save, so a policy that breaks access is refused. If `console` gets a new IP (section 3), update `hosts`.

On the Host, Chrome also needs **Use secure DNS** off (`chrome://settings/security`), as on the Phone: with it on, it cannot find `console` (`DNS_PROBE_FINISHED_NXDOMAIN`) although the rest of macOS can.

Check from the Host: `curl -m 5 -o /dev/null -w "%{http_code}\n" https://console.tail1234.ts.net` prints `200`.

## 6. HTTPS certificates and Serve

- Admin console > DNS: **MagicDNS** on and **HTTPS Certificates** enabled. The Console asks for its certificate on its first HTTPS request, so the first page load can take a few seconds.
- Previews (a later issue) publish ports with `tailscale serve` on the Host's own node. The first `tailscale serve` on a tailnet prints a link to enable Serve: open it once.
- Ports 443 and 8443 on the Host's node are taken by OrbStack, so Previews use other ports. The Console's own 443 is on the `console` node and does not clash.

## 7. Phone (Android)

1. Install Tailscale from the Play Store, log in, and leave it connected.
2. **Turn off Android Private DNS:** Settings > Network & internet > Private DNS > Off. **Turn off Chrome Secure DNS:** Chrome > Settings > Privacy and security > Use secure DNS > off. If either is on, `*.ts.net` names do not resolve and the Console does not open.
3. Open `https://console.tail1234.ts.net` in Chrome, then ⋮ > **Add to Home screen** > Install. The Console opens as its own app. If it says "Can't connect to the site", check that Tailscale is connected on the Phone (the VPN key icon in the status bar).
4. **Termius with mosh**, the shell on the Phone:
   - Keychain: generate an ed25519 key, and add its public key to `~/.ssh/authorized_keys` on the Host.
   - New host: address `my-mac-mini` (or `my-mac-mini.tail1234.ts.net`), your macOS user name, that key.
   - Turn on **Mosh** for the host. In its mosh server command, use the full path `/opt/homebrew/bin/mosh-server`: a non-interactive SSH session does not have Homebrew on its PATH. If mosh reports a missing UTF-8 locale, prefix it with `LANG=en_US.UTF-8`.
   - Startup snippet: `/opt/homebrew/bin/tmux new -A -s main`, which attaches to the default session or creates it again after a reboot.

## 8. Laptop (Windows)

1. Install Tailscale, log in.
2. **VS Code Remote-SSH**, for real coding on the Host:
   - In PowerShell: `ssh-keygen -t ed25519`. Add `~\.ssh\id_ed25519.pub` to `~/.ssh/authorized_keys` on the Host.
   - In `~\.ssh\config` on the Laptop:

     ```
     Host my-mac-mini
       HostName my-mac-mini.tail1234.ts.net
       User <your macOS user name>
     ```

   - Install the **Remote - SSH** extension, then Remote-SSH: Connect to Host… > `my-mac-mini`. If VS Code asks for the platform, choose macOS.
3. The Console in a browser tab: `https://console.tail1234.ts.net`.
4. Screen Sharing, the emergency way in: a VNC client to `my-mac-mini:5900` with your macOS user and password.

## 9. Claude sessions

The Console runs each Claude session as the real `claude` in a tmux session of its own, `cs-<first 8 characters of its id>`, started with your login shell so Claude gets your full environment (ADR 0006). Remote Control is not used, so no copy of the transcript is kept for claude.ai. List them with `tmux ls`; attach to one from any terminal with `tmux attach -t cs-…` (the Phone, the Laptop and the terminal all see the same screen). Quitting Claude closes its tmux session; there is no shell behind it. Once per Host, in a terminal on the Host (at the Host, or Termius from the Phone or Laptop):

1. Log in to Claude Code with a subscription account (`claude`, then `/login`).
2. Turn off "Help improve Claude" at https://claude.ai/settings/data-privacy-controls, so your sessions are kept 30 days on Anthropic's side and not used for training. Prompts and code still go to Anthropic's API: that is where the model runs.
3. A folder you have never opened with Claude asks whether you trust it. The Console shows that question on the Terminal screen; answer it there.

**Session status (the Sessions tab).** Every Claude session on the Host, including ones started in Ghostty or Termius, reports Working, Needs you, Done, Failed or Ended through Claude Code hooks. The setup script asks once, then merges one entry per event into `~/.claude/settings.json`; each runs `'<Console executable>' hook` in the background (`async`), so it never slows Claude down. The one exception is `PermissionRequest`, which runs `'<Console executable>' hook --wait` in the foreground with a timeout of 600 seconds, so that you can answer the prompt from the board (below). Only the Console's own entries are touched, and a copy of the file is kept as `settings.json.console-backup-<date>` whenever it changes. `console hook` sends the event over a socket only your user can open, `~/Library/Application Support/Console/console.sock`; it does nothing when the Console is off, and prints nothing except your answer to a permission prompt. Two gaps are covered from the session's transcript, never its screen: after Esc, the transcript's "Request interrupted" line makes the session Done; a `claude` that was killed reports nothing, so a session outside the Console is Ended after two quiet hours. The board is kept in `~/Library/Application Support/Console/sessions.json`, so after the Console restarts the sessions are as they were (without any Allow or Deny buttons), and after the Host restarts the ones from before show as Ended, with Resume. One known limit: approving a permission in the terminal sends no event, so the session stays under Needs you, with its buttons if it had them, until the approved command finishes. A tap then changes nothing: Deny does not stop a command that is already running. To take the hooks out:

```sh
"$HOME/Library/Application Support/Console/bin/console" hooks uninstall
```

**Allow or Deny.** When a session asks to run a Bash command, its row under Needs you (and on its Project's screen) shows the folder and the whole command, with **Deny** (one tap) and **Allow** (asks you to confirm). The terminal keeps asking at the same time, and whichever answers first counts. If the Console is off, restarts, or you do not answer within about ten minutes, nothing is decided: answer in the terminal. There are no buttons for other tools, for a subagent's prompt, for an unattended run (`claude -p`), or for a command the row could not show exactly (over 600 characters or 12 lines, control or invisible characters, stacked combining marks, or unusual options such as turning the sandbox off); open the session's Terminal screen, or for one that has none (started outside tmux, or refused, below), answer on the Host. A Claude session that was already running when the setup script added `--wait` keeps the old hook and shows no buttons until it is restarted.

**Sessions started in your own tmux (Ghostty or Termius).** A Claude session you started in tmux yourself can be opened from the Phone. One started outside tmux cannot: the Console has no way into a plain Ghostty tab. So that Ghostty sessions start in tmux, add this to `~/.zshrc` on the Host:

```sh
alias cc='tmux new -A -s "cc-$(basename "$PWD" | tr .: __)" claude'
```

In a new terminal, `cc` in a project folder starts Claude in a tmux session named after the folder (`.` and `:` become `_`), and running it again there attaches to that session instead of starting a second one. Two folders with the same name share the session name, so the second `cc` attaches to the first folder's Claude. Run it outside tmux: inside, tmux refuses to nest sessions, and `claude` alone is already enough. Note that `cc` is also the name of the C compiler on macOS; the alias shadows it in your interactive shell (`command cc` still runs the compiler).

- **On the board** such a row has a chevron (›) and no End. Tapping it opens the Terminal screen with the key bar and composer, without the Scrollback button and the paperclip. A row that cannot open says why: "Started outside tmux. Start it with the cc alias to open it here.", "Claude shares its window with other panes" (Claude's window has another pane: the screen would show it), "Claude is no longer in this pane" or "This tmux server is not the owner's".
- **What it shows** is Claude's pane, through a temporary session `cv-<first 8 of the id>` tagged `@console-view` (`tmux ls` lists it while it is open), whose one window is Claude's: the same window as in your session, linked to the view (`link-window`), so it has no other window to show. Opening it starts no shell. tmux's prefix and your key bindings do nothing there, so it cannot switch to another session or window; the keys go to Claude. Your own sessions, windows and panes are not changed, and the Console adds no key bindings. The Console removes only sessions it tagged: a session of yours named `cv-…` is left alone (one with exactly a view's name makes that Open refuse).
- **Size.** While the Phone is attached, that one window takes the Phone's size (48×28 against 120×40 in a measurement with test terminals on tmux 3.8). It returns when you use Ghostty or the Phone leaves. Other windows keep their size. With the Phone and the Laptop both open on it, the window takes the size of whichever was used last.
- **Ending.** The screen says the session ended when Claude exits (its exit hook, `/exit` or logout, closes the view at once; the hook is asynchronous, so the check below may come first) or when the pane is gone, dead or back at a shell, checked every 0.2 s. `/clear`, a `/resume` inside Claude, and a `claude -p` that Claude runs in its pane do not close it. When Claude's window closes, the view goes at once. If you split Claude's window or select another pane of it, the screen leaves the terminal and says "Claude shares its window with other panes" until Claude's pane is alone in its window again. Until the next check, up to about 0.2 s, the other pane can show on the Phone; after a plain split the new pane is the active one, so what is typed or sent from the Phone in that time can go into it. If you move Claude's window (`move-window`, also to another session) or swap it with another window, the screen stays on it; if you join Claude's pane to another window (`join-pane`), it says the window is shared, as above. If you kill your own session while the screen is open, Claude's window stays in the view and Claude keeps running there until the view goes: when the last screen on it leaves, and also when the Console turns off or restarts, so in this state `console off` or a restart ends Claude. Then it ends with the view (as your kill would have ended it), and if that was the last session on that tmux server, the server exits too. Meanwhile the row still opens on that view from another device.
- **Your tmux config and the view.** The view is a tmux session like any other, so your global hooks (`session-created`, `window-linked`, `session-closed`, …) run when it is made and removed. A hook that adds a window to new sessions would put that window in the view: the Console then removes the view at once and the row and screen say "A hook or option in your tmux config changes new sessions, so a view cannot show Claude alone"; it tries again after a minute. A global `destroy-unattached on` is fine.
- **Windows made while the Phone is on.** If Claude runs `tmux new-window` (to start a dev server, say) while the Phone was the last to type, tmux makes that window in the view. Within 0.2 s the Console moves it to your session, with what runs in it untouched, and the Phone stays on Claude; the same goes for a window you make in a `cv-…` session or move into it. Closing the screen or `console off` move such windows to your session first too. If tmux refuses a move, the Console leaves the view in place (`tmux ls` still lists it) and tries again when the session is next opened or the Console turns off or restarts. If you have ended your own session while a view is open, there is nowhere to put them: windows left in the view, Claude's included, end when the view does. If Claude was typed at a shell prompt in tmux and is killed or crashes (it sends no exit hook then), that shell can receive keys until the next check, up to about 0.2 s; a session started with the `cc` alias has no shell behind Claude. `console off` and a Console restart remove the views and never end your sessions; once `console off` has succeeded the screen says "The Console turned off" (if it fails, the Console stays on and so do the views). Two cases can still lose such a window: one made in the view in the last fraction of a second before the screen closes is destroyed by tmux with the view; and a view kept after a failed move can be removed, windows included, by a later sweep if Claude's window has closed by then.
- **`/clear`** starts a new session in the same pane: the old row links to the new one and a Terminal screen open on it follows (claude 2.1.346). Known limit: the Project screen's Past sessions still offers Resume for the conversation from before the `/clear`.

**Notifications.** On each device that should get them: Home > **Host OK** > **Notifications** > **On**, allow the prompt, then **Send a test notification**. A notification comes when a Claude session needs you, is done or has failed, also while the Console is open; tapping it opens the session's Terminal screen, or the Sessions tab for one that cannot open. Each session keeps one notification, the newest. Nothing is sent for a Console restart, a new or cleared session, a turn you stopped with Esc, or an unattended run (`claude -p`). The Console sends to the browser's push service (Google's for Chrome), so the Host needs the internet; the text is encrypted for your browser, and it can show on the lock screen. The push key and the subscriptions are in `~/Library/Application Support/Console/push.json`, which only your user can read; delete it and restart the Console to start over, then turn notifications off and on on each device.

**Services (the Services tab).** The Host's Docker containers, grouped by Compose project (containers of none are under Other), each Running, Unhealthy, Crashed or Stopped. **Crashed** means it ended without anyone asking it to stop, or keeps restarting: a `docker stop` or `kill` anywhere on the Host counts as asking, whatever exit code follows. One that ended while the Console was not watching shows Stopped for exit 0, 137 or 143 and **Exited (n)** otherwise. Tap a container for Stop or Start and Restart; Stop offers Undo. A crashed one also restarts from its row. **Restart all** restarts only the containers of a Compose project that are up: one that is down stays down, so a one-time job such as a migration is not run again, whether it succeeded or failed. A crashed one has its own Restart. A notification comes when a container becomes Crashed or Unhealthy, once until it has been well for a minute. The Console only runs `docker ps`, `inspect`, `events`, `start`, `stop` and `restart`, never removes anything, and `console off` leaves every container as it is. Why each container ended is kept in `~/Library/Application Support/Console/services.json`.

**Logs.** A container's screen shows its log live, from the last 500 lines, following the newest; scroll up to stop and tap **Live** to go back. Colour codes are removed, a line over 8 KB is cut, and the page keeps 1500 lines. A stopped container shows its last lines and "Not running". The Console runs `docker logs` only while the screen is open and never writes a log line to its own log or into a notification.

### Turning the Console off and on

The setup script puts a pilot-light icon in the Host's menu bar: a filled centre means on, a hollow one off. Its menu shows what the Console is using, turns it off (asking first, naming the Claude sessions that will end) or on, and opens it in the Host's browser.

- **Start at login** unticked: the icon does not come back at the next login. The Console is not affected.
- **Quit menu bar item** leaves the Console as it is. To get the icon back: `launchctl kickstart gui/$(id -u)/io.github.darukristian16.console.menu`.
- Its log is `~/Library/Logs/Console/menubar.log`.

The same from a terminal: in one on the Host that is not one of the Console's own sessions (Ghostty, or Termius; `off` refuses to run inside one):

```sh
CONSOLE="$HOME/Library/Application Support/Console/bin/console"
"$CONSOLE" status   # On or Off, memory in use, the Claude sessions it runs
"$CONSOLE" off      # ends the Claude sessions the Console started, then stops it
"$CONSOLE" on
```

- `off` ends only what the Console started. Your own tmux sessions, Claude sessions started in Ghostty or Termius, and Docker containers keep running.
- It stays off after a reboot, and `scripts/setup-host.sh` updates it without turning it on.
- While it is off the Phone cannot reach it, so turning it on needs the Host (a terminal there, or Screen Sharing).
- The ended sessions are listed as Ended, with Resume, once it is on again.
- A restart of the Console (an install, a crash) is not `off`: its sessions keep running.

## 10. Later issues

- **Menu bar item** (issue 06): its own launch agent, added to the setup script then.
- **Uninstalling Parsec** (issue 19): once the Console covers the daily jobs. Switch off the prototype's Serve port then: `tailscale serve --https=47643 off`.

## 11. Manual checks

Record the date and the result each time.

**Setup script twice.** Run `scripts/setup-host.sh`. Run it again: the second run must end with "Nothing changed" and ask for no password.

**Reboot.** Restart the Host (Apple menu > Restart) and do not touch it. Within a few minutes after the login, without logging in by hand:

- `launchctl print gui/$(id -u)/io.github.darukristian16.console | grep state` shows `state = running`.
- `~/Library/Logs/Console/console.log` has a new `serving https://console…` line.
- The Console opens on the Phone.

**Projects list (on the Phone).** The Projects tab lists every repo in `~/dev/projects`. Search narrows it by name; a name that matches nothing shows "No Project matches …". Add `~/Downloads` (or another folder) and `~`; hide one repo from its Project screen. Rerun `scripts/setup-host.sh` (it restarts the Console when the executable changed): the added folders and the hidden repo are as you left them, and Hidden projects can show the repo again.

**Claude sessions (on the Phone).** Open a Project and tap New session, This folder, Start: the Terminal screen shows Claude. Ask Claude to run `node -v` and `git status` in its Bash tool: both work (the session has your shell's PATH). Go Back: the Project lists the session as Running and the Projects row says "1 session". On the Host, `tmux ls` lists `cs-…`. Start a second one in "A new worktree": Claude works in a new git worktree. End one from its row (confirm in the sheet): it leaves the list and `tmux ls`. Rerun `scripts/setup-host.sh` after a rebuild while a session runs: the session is still listed and its Terminal screen still works.

**Sessions board (on the Phone).** In Ghostty on the Host, outside tmux, run `claude` in any repo and send a prompt: the Sessions tab lists it under Working, then Done with Claude's last line, and its row opens nothing. Ask it to run a Bash command that needs permission: the row moves to Needs you, the Sessions tab shows a count, and the Project's row on Projects says Needs you. Press Esc while a command runs: within a few seconds the row is Done ("Interrupted"). `/exit`: the row moves to Ended. A session started from the Console shows its status too and opens its Terminal screen. Run `scripts/setup-host.sh` again: the hooks line says `ok`.

**Sessions started in your own tmux (on the Phone, issue 24).** In Ghostty on the Host, with the `cc` alias above, run `cc` in a repo and send a prompt. On the Phone tap its row under Sessions: Claude shows. Send a line from the composer, press Esc and ⇧Tab, and answer a question from the key bar: each reaches Claude. Go Back and use Ghostty: its window is full size again and `tmux ls` lists no `cv-` session. Open it again and `/exit`: the screen says the session ended. A `claude` started without tmux has no chevron and says to use the alias.

**Install and notifications (on the Phone, issue 17).** Reopen the Console in Chrome or install it (section 7): the app has the pilot-light icon and opens full screen. Turn notifications on and send the test one: it arrives. Lock the Phone, then from Ghostty give a `cc` session a short prompt: "Done" arrives; tap it and the session opens. Ask for a command that needs permission: "Needs you" arrives and replaces the older one of that session. Press Android Back on the screen a notification opened and note where it goes.

**Services (on the Phone, issue 07).** The Services tab lists your containers by Compose project. Stop one: it shows Stopped, and Undo brings it back. Restart one from its screen, and Restart all on a group: its one-time jobs stay Stopped. Kill a container's process from outside Docker: it shows Crashed, a notification arrives, and tapping it opens the container.

**Service logs (on the Phone, issue 08).** Open a running container: its newest lines show and new ones arrive. Scroll up: it stays where you left it and **Live** appears; tap it. Lock the Phone for a minute and unlock: the lines go on with none doubled. Stop the container: the log stays and says Not running.

**Files and photos to a session (on the Phone).** On a session's Terminal screen, tap the paperclip beside the message field and pick a screenshot, a photo or any file (the Phone offers its camera, photos and files). The file's path is added to the field, unsent; type your question after it and Send. Files land in `~/Library/Caches/Console/uploads/<first 8 of the session id>/` under a name the Console makes (the extension is kept, or worked out for a picture without one); only you can read them, and macOS may clear that folder when it needs the space. The most it takes is 25 MB. A session started by the Console passes Claude that folder (`--add-dir`), and Claude reads files there without asking. Sessions started before the installed build do not have it: start a new one. If Claude asks "Adding a new directory" when a session starts, the folder is no longer marked trusted (a running Claude can overwrite `~/.claude.json`): run `scripts/setup-host.sh` from a terminal and answer `y`. To undo, remove the uploads folder's entry from `projects` in `~/.claude.json`.

**Past sessions and Resume (on the Phone).** Open a Project you have used Claude in: Past sessions lists its sessions newest first, each with its first prompt and when it started ("Today, 09:37"), ten at most with Show all (N) under them. Resume one: its Terminal screen opens with the same conversation, the row leaves Past sessions and shows under Claude sessions. `/exit` it: on the Sessions tab it is Ended, with Resume. Restart the Host (as in Reboot above): every session the board knew is Ended, with Resume, and nothing resumed on its own.

| Date | Check | Result |
|---|---|---|
| 2026-12-07 | Setup script, first run | tmux, mosh and Screen Sharing installed or turned on, agent installed; `console` kept its tailnet identity from the existing state folder |
| 2026-12-07 | Setup script, second run | "Nothing changed: the Host was already set up.", no password asked |
| 2026-12-07 | Console killed | launchd started it again within a second and it served again |
| 2026-12-07 | Opened on the Phone (agent running) | Home loads, "Host OK" |
| 2026-12-07 | Host restarted, no hand login | automatic login, agent started on its own (first run since boot); serving 18 s after boot; opened on the Phone |
| 2026-12-07 | Setup script after a rebuild (issue 03 merged) | first try: the agent was only kickstarted and launchd refused the new executable (`last exit reason = OS_REASON_CODESIGNING`), Console down; the script now unloads and reloads the agent and checks it is running. Rerun: new executable running and serving; the run after it said "Nothing changed" |
| 2026-12-07 | Projects list on the Phone | every repo in ~/dev/projects listed (long paths cut with …); ~/Downloads and ~ added; a repo hidden and shown again from Hidden projects |
| 2026-12-07 | Old Remote Control stopped before installing issue 04 | `rc-mac-remote-dev` window killed; no `claude remote-control` process left |
| 2026-12-07 | Claude sessions on the Phone (issue 04) | New session in mac-remote-dev opened the Terminal screen; a session started earlier was adopted after the Console restarted; Claude ran `node -v` (v24.19.0) and `git status` in its Bash tool |
| 2026-12-07 | Phone key row and composer (issue 20) | ↓ ⏎ answered Claude's first-run menu; the composer sent a prompt; Claude's symbols (⏵⏵) draw with the bundled symbol font; tmux focus-events hint gone |
| 2026-12-07 | Privacy: session absent from claude.ai (issue 04) | the Console-started mac-remote-dev session is not listed at claude.ai/code |
| 2026-12-07 | Hooks end to end, before installing (issue 21) | real claude 2.1.337 with the installed hook shape (async) against a dev Console: start → Done, prompt → Working → Done ("hello"), permission → Needs you, Esc during the command → Done "Interrupted", `/exit` → Ended; a Console session was adopted after a restart. Found and fixed: pane ids repeat across tmux servers, so panes match only on the Console's server |
| 2026-12-08 | Sessions board on the Phone (issue 21) | a Console session: hello → Working → Done; manual mode, a Bash command → Needs you and the Sessions tab ▲1; approved, Esc during the command → Done "Interrupted"; `/exit` → Ended. Sessions started in Ghostty were listed too |
| 2026-12-08 | Setup script, hooks step on a second run | first try: `changed` and a new backup each run, because Claude Code saves settings.json with its own key order; fixed (a right Console hook is left as it is). Rerun: hooks `ok`, "Nothing changed", no new backup |
| 2026-12-08 | Past sessions and Resume on the Phone (issue 22) | mac-remote-dev listed its past sessions with first prompt and "Today, 10:06 AM" / "Yesterday, 08:54 PM"; the running session not among them. Resume opened the same conversation; `/exit` → "This session has ended", back in Past sessions, and on the Sessions tab Ended with Resume. Found and fixed: the list was ordered by last write, not by the start time it shows (09:58 above 10:06); now by start time, reinstalled and seen right |
| 2026-12-08 | Host restarted with sessions on the board (issue 22) | every session from before the boot Ended with Resume on the Phone; none resumed on its own; sessions started after the boot listed as usual |
| 2026-12-08 | Insert, ⇧Tab and dictation on the Phone (issue 20) | Insert put "say hi" at Claude's prompt unsent, ⏎ sent it; ⇧Tab moved auto mode → plan mode; Google voice typing filled the composer ("Hello") and Send sent it |
| 2026-12-08 | Scrollback on the Phone (issue 20) | passed on the live build `f98f60e` (PR #12), after fixes to rows that wrapped early, found from Phone screenshots |
| 2026-12-09 | Files and photos to a session on the Phone (issue 20) | a new session opened straight to Claude's prompt; a gallery screenshot and a camera photo each came back as a path ending in `.jpg`, both added to the field unsent; "what's in this picture?" sent, and Claude read both files with no permission prompt and answered. Found and fixed first: Claude asked "Adding a new directory … trust it?" in every new session (print mode, used in the first test, skips that question); the uploads folder is now marked trusted once, by the setup script |
| 2026-12-09 | Resume from the ended screen on the Phone (issue 22) | after `/exit` the screen said "This session has ended" with Resume this session; on a session ended before any message, Resume said "No transcript of this session is left in …, so it cannot be resumed" (as designed: Claude writes no transcript until the first message); on a session that had a conversation, Resume brought it back on the Terminal screen with the earlier messages |
| 2026-12-09 | Sessions start at the Phone's size (issue 25) | after one Terminal screen had been opened on the Phone, a new session and a resumed one each showed Claude's banner once in Scrollback (before: twice, from the 120×40 start). The first start on a device still starts at 120×40 |
| 2026-12-10 | Pinned projects on the Phone (issue 05) | passed: a pinned Project listed under Pinned projects with its unpin button and session count, the rest under Other projects |
| 2026-12-10 | Console off and on (issue 06, first part) | in Ghostty on the Host: `status` said On, 524 MB, 1 Claude session; `off` left no Console process, the session Ended and the owner's `main` tmux session running, and a Claude session started in Ghostty carried on; `on` brought it back, and on the Phone the ended session was under Past sessions and Resume reopened its conversation. Not checked: that it stays off after a reboot |
| 2026-12-10 | Menu bar item (issue 06) | the setup script installed it and the Console's session survived; the menu showed On, 118 MB, 1 Claude session; Turn Console Off asked, naming the session; off showed Off, Nothing running, the hollow icon and Open Console greyed; on again from the menu. Open Console first failed: the access rule still denied the Host, and Chrome with Secure DNS did not find the name; with both changed the page opened on the Host. Not tried by hand: Start at login, Quit menu bar item |
| 2026-12-10 | Emoji in Scrollback on the Phone (issue 30) | a new session asked to print `[✅ 👨‍👩‍👧 🇯🇵 が 👍🏽 ❤️]`: in Scrollback the prompt's line and Claude's answer each showed every emoji whole and the closing `]` (before: ❤️ painted over it). The live terminal not looked at |
| 2026-12-12 | Allow or Deny from the Phone (issue 23) | installed; on the Phone (dark theme) a Console session in Manual mode asking `touch test-file` showed on Sessions under Needs you with the folder, the whole command, Deny and Allow; Allow opened the confirm sheet with the same command; after Allow the file existed on the Host (09:19). A second prompt left unanswered lost its buttons after about ten minutes and stayed Needs you in the terminal. The owner reports that answering in the terminal first took the buttons away (not seen by me). Deny on a Console session: the row said "Sent Deny from the Console", the terminal showed "Denied from the Console by the owner" and Claude did not create the file. A session started in Ghostty (claude 2.1.346) showed the same buttons on the Phone; the owner reports that answering it from the Phone worked (not seen by me). Not tried by hand: light theme, desktop width |
| 2026-12-12 | Sessions started in your own tmux, on the Phone (issue 24) | installed from `b69bbae` (claude 2.1.346); the owner reports it works. Seen in the owner's screenshots: the row of the tmux session had a chevron, the two started outside tmux said to use the cc alias; the Terminal screen showed Claude with the key bar and composer and the answer to "say hi"; Esc opened Rewind; ⇧Tab changed the mode to manual; after `/clear` the screen stayed on the new session; after `/exit` it said "This session has ended" with Resume. On the Host afterwards `tmux ls` listed only `main`. Not seen by me: the Ghostty window's size. Not tried: a permission prompt in a view |
| 2026-12-12 | Install and notifications on the Phone (issue 17) | installed from `3ec7206` (claude 2.1.346); the owner reports installing and the test notification work. Seen in the owner's screenshots: "Done" on the lock screen for two sessions; after a tap the `cc` session's Terminal screen; "Needs you" with the command's description, in place of that session's "Done". Found and fixed after: the screen opened from a notification wrote the folder in full, not from `~` (checked by test, not yet on the Phone). Not checked: Android Back after a tap, "Failed" |
| 2026-12-12 | Services on the Phone (issue 07) | installed from `00f28e2` (OrbStack, Docker 29.8.2); the owner reports it works. Seen in the owner's screenshots, on test containers: Running, Stopped, Crashed and Unhealthy; after Restart all the running ones restarted and the finished job stayed Stopped; Stop showed Stopped with Undo, and Undo started it; "crash · Crashed" (exit 3) and "sick · Unhealthy" arrived on the lock screen and a tap opened each container. Not tried by hand: a container killed from outside Docker, a paused one, Android Back after a tap |
| 2026-12-15 | Service logs on the Phone (issue 08) | installed from `e0e0ad4` (OrbStack); on test containers printing a line a second and about 500 a second, the owner reports it works (no screenshots). Android Back after a tapped notification still not checked |
| 2026-12-15 | Host health on the Phone (issue 15) | installed from `8c13d7f`; owner's screenshots: pill `Disk 89%` with a triangle; screen showed Disk 89% · 22.2 GB free, CPU 18%, Memory 15 GB of 16 GB, Uptime 16 h 52 min. Tailscale and Signed in showed Unknown: the Tailscale app's command starts its window instead of answering when `TERM` is unset (launchd); fixed with `TERM=dumb` and reinstalled from `98a5528`. The owner says Tailscale is off on the Host (matches `Stopped` read in a shell), but the Tailscale rows were not seen again after the fix. Disk and signed-out pushes not checked on the Phone |
| 2026-12-16 | Quick commands on the Phone (issue 14) | installed from `f6eefc3`; owner reports it works (no screenshots, so which of the steps were tried is not recorded: save and run, ask first, Stop, the finished-run notification). Not seen: Android Back after a tapped run notification; a Console off with a run going on the real Host |
| 2026-12-16 | Home inbox on the Phone (issue 16) | installed from `169f6a3`; owner's screenshots: a Disk nearly full card ("90% used, 20 GB free · 6 min ago") with Open Host health and a Home tab badge of 1; Pinned projects, Also running and Recent Quick commands (Done, Stopped, Done) listed; Open Host health opened Host health (88%, Tailscale Off, Signed in Yes); after the card was dismissed, All quiet and no badge. Seen: the card's text keeps the percentage from when it was raised (90%) while the pill and Host health say 88%. Not seen: a Claude session card, Clear all, the same Home on the Laptop |
