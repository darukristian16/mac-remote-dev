#!/bin/bash
# Prepare the Host, or rebuild it: tmux and mosh, Remote Login, Screen Sharing, the default tmux
# session, the Console built, installed and started by its launchd agent at login, its menu bar item
# by a second one, and the Console's Claude Code hooks merged into ~/.claude/settings.json and the
# uploads folder marked trusted in ~/.claude.json (each asked once, with a backup).
#
# A Console turned off with `console off` is updated but left off.
#
# Re-runnable: every step checks first and changes only what is missing. A second run changes
# nothing and says so. sudo is asked for only when Remote Login or Screen Sharing must be turned on.
#
#   scripts/setup-host.sh --allow my-laptop,my-phone   # first run
#   scripts/setup-host.sh                              # later runs keep the installed --allow
#
# The manual steps (tailnet login, key expiry, access rule, Phone settings) are in docs/runbook.md.
set -euo pipefail
trap 'echo "  FAILED   setup-host.sh line $LINENO: $BASH_COMMAND" >&2' ERR

LABEL="io.github.darukristian16.console"
SUPPORT="$HOME/Library/Application Support/Console"
BIN="$SUPPORT/bin/console"
STATE_DIR="$SUPPORT/tsnet"
LOG_DIR="$HOME/Library/Logs/Console"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
MENU_LABEL="$LABEL.menu"
MENU_PLIST="$HOME/Library/LaunchAgents/$MENU_LABEL.plist"
TMUX_SESSION="main"
BREW_PREFIX="/opt/homebrew"
REPO="$(cd "$(dirname "$0")/.." && pwd)"
DOMAIN="gui/$(id -u)"

usage() {
	sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'
	exit "${1:-0}"
}

allow=""
while [ $# -gt 0 ]; do
	case "$1" in
	--allow) [ $# -ge 2 ] || usage 2; allow="$2"; shift 2 ;;
	--allow=*) allow="${1#--allow=}"; shift ;;
	-h | --help) usage 0 ;;
	*) echo "unknown argument: $1" >&2; usage 2 ;;
	esac
done

changes=0
warnings=0
ok() { printf '  ok       %s\n' "$*"; }
changed() { printf '  changed  %s\n' "$*"; changes=$((changes + 1)); }
warn() { printf '  WARNING  %s\n' "$*"; warnings=$((warnings + 1)); }
fail() { printf '  FAILED   %s\n' "$*" >&2; exit 1; }
step() { printf '\n%s\n' "$*"; }
port_open() { nc -z -G 2 127.0.0.1 "$1" >/dev/null 2>&1; }

[ "$(uname -s)" = Darwin ] || fail "this script is for the Host (macOS)"
[ "$(id -u)" -ne 0 ] || fail "run as your own user, not with sudo; it asks for sudo when needed"

# --allow: from the argument, else from the installed agent, else required.
if [ -z "$allow" ] && [ -f "$PLIST" ]; then
	args=$(/usr/libexec/PlistBuddy -c 'Print :ProgramArguments' "$PLIST" 2>/dev/null | sed 's/^ *//') || args=""
	allow=$(printf '%s\n' "$args" | awk 'prev == "--allow" { print; exit } { prev = $0 }')
fi
[ -n "$allow" ] || fail "--allow is required on the first run: the tailnet machine names of the Laptop and the Phone"
[[ "$allow" =~ ^[a-z0-9-]+(,[a-z0-9-]+)*$ ]] || fail "--allow must be comma-separated machine names (a-z, 0-9, -), got \"$allow\""

step "Host programs"
[ -x "$BREW_PREFIX/bin/brew" ] || fail "Homebrew is not installed: see https://brew.sh, then run this again"
for f in tmux mosh; do
	if "$BREW_PREFIX/bin/brew" list --formula "$f" >/dev/null 2>&1; then
		ok "$f installed"
	else
		"$BREW_PREFIX/bin/brew" install --quiet "$f"
		changed "$f installed"
	fi
done

step "Ways in"
if port_open 22; then
	ok "Remote Login on"
else
	echo "  Remote Login is off; turning it on needs your password."
	sudo /usr/sbin/systemsetup -setremotelogin on >/dev/null 2>&1 ||
		sudo /bin/launchctl enable system/com.openssh.sshd
	sudo /bin/launchctl bootstrap system /System/Library/LaunchDaemons/ssh.plist 2>/dev/null || true
	sleep 1
	if port_open 22; then changed "Remote Login on"; else
		warn "Remote Login is still off: System Settings > General > Sharing > Remote Login"
	fi
fi
if port_open 5900; then
	ok "Screen Sharing on"
else
	echo "  Screen Sharing is off; turning it on needs your password."
	sudo /bin/launchctl enable system/com.apple.screensharing
	sudo /bin/launchctl bootstrap system /System/Library/LaunchDaemons/com.apple.screensharing.plist 2>/dev/null || true
	sleep 2
	if port_open 5900; then changed "Screen Sharing on"; else
		warn "Screen Sharing is still off: System Settings > General > Sharing > Screen Sharing"
	fi
fi

step "Coming back after a reboot (checked, never changed)"
if fdesetup status 2>/dev/null | grep -q 'FileVault is Off'; then
	ok "FileVault off"
else
	warn "FileVault is on: after a reboot the Host waits at the unlock screen and the Console stays down"
fi
if [ "$(defaults read /Library/Preferences/com.apple.loginwindow autoLoginUser 2>/dev/null)" = "$(id -un)" ]; then
	ok "automatic login as $(id -un)"
else
	warn "automatic login is not set to $(id -un): System Settings > Users & Groups > Automatically log in as"
fi

step "Default tmux session"
TMUX_BIN="$BREW_PREFIX/bin/tmux"
if "$TMUX_BIN" has-session -t "=$TMUX_SESSION" 2>/dev/null; then
	ok "tmux session \"$TMUX_SESSION\" running"
else
	"$TMUX_BIN" new-session -d -s "$TMUX_SESSION" -c "$HOME"
	changed "tmux session \"$TMUX_SESSION\" started (attach with: tmux new -A -s $TMUX_SESSION)"
fi

step "Console"
command -v mise >/dev/null 2>&1 || [ -x "$BREW_PREFIX/bin/mise" ] || fail "mise is not installed: brew install mise"
MISE=$(command -v mise 2>/dev/null || echo "$BREW_PREFIX/bin/mise")
(cd "$REPO" && "$MISE" install --quiet && "$MISE" exec -- make build) >"$REPO/bin/.setup-build.log" 2>&1 ||
	fail "build failed; see $REPO/bin/.setup-build.log"
mkdir -p "$(dirname "$BIN")"
binary_changed=0
if [ -f "$BIN" ] && cmp -s "$REPO/bin/console" "$BIN"; then
	ok "executable up to date ($BIN)"
else
	install -m 0755 "$REPO/bin/console" "$BIN.new" && mv -f "$BIN.new" "$BIN"
	changed "executable installed ($BIN)"
	binary_changed=1
fi

if [ -d "$STATE_DIR" ]; then ok "state folder present ($STATE_DIR)"; else
	mkdir -p "$STATE_DIR" && chmod 700 "$STATE_DIR"
	changed "state folder created ($STATE_DIR); first start needs a tailnet login, see docs/runbook.md"
fi
if [ -d "$LOG_DIR" ]; then ok "log folder present ($LOG_DIR)"; else
	mkdir -p "$LOG_DIR"
	changed "log folder created ($LOG_DIR)"
fi

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
new_plist=$(mktemp)
menu_new=$(mktemp)
trap 'rm -f "$new_plist" "$menu_new"' EXIT
cat >"$new_plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>$LABEL</string>
	<key>ProgramArguments</key>
	<array>
		<string>$(xml "$BIN")</string>
		<string>--state-dir</string>
		<string>$(xml "$STATE_DIR")</string>
		<string>--allow</string>
		<string>$allow</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>$BREW_PREFIX/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>WorkingDirectory</key>
	<string>$(xml "$HOME")</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>$(xml "$LOG_DIR/console.log")</string>
	<key>StandardErrorPath</key>
	<string>$(xml "$LOG_DIR/console.log")</string>
</dict>
</plist>
EOF
plutil -lint -s "$new_plist" || fail "generated agent file is not valid"

# Each of these takes the agent's label (and bootstrap its file); default: the Console's.
loaded() { launchctl print "$DOMAIN/${1:-$LABEL}" >/dev/null 2>&1; }
# Disabled by `console off`, or the menu bar item by unticking "Start at login". Not a pipe: grep -q
# would end it early and fail under pipefail.
turned_off() { [[ "$(launchctl print-disabled "$DOMAIN" 2>/dev/null)" == *"\"${1:-$LABEL}\" => disabled"* ]]; }
bootstrap() {
	local _ plist="${2:-$PLIST}"
	for _ in 1 2 3 4 5; do
		launchctl bootstrap "$DOMAIN" "$plist" 2>/dev/null && return 0
		sleep 1
	done
	fail "launchctl bootstrap $DOMAIN $plist failed; see the logs in $LOG_DIR"
}
unload() {
	local _
	launchctl bootout "$DOMAIN/${1:-$LABEL}" 2>/dev/null || true
	for _ in 1 2 3 4 5 6 7 8 9 10; do loaded "${1:-}" || return 0; sleep 1; done
}
running() { [[ "$(launchctl print "$DOMAIN/${1:-$LABEL}" 2>/dev/null)" == *"state = running"* ]]; }
# An agent must be running a few seconds after it is (re)loaded; say why if not.
check_running() {
	local _ info why label="${1:-$LABEL}"
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		running "$label" && return 0
		sleep 1
	done
	info=$(launchctl print "$DOMAIN/$label" 2>/dev/null || true)
	why=$(printf '%s\n' "$info" | awk -F' = ' '/last exit (reason|code)/ { print $2; exit }' || true)
	fail "the agent $label is not running${why:+ (last exit: $why)}; see the logs in $LOG_DIR"
}

# A Console started by hand on the same state folder would fight the agent for the tailnet identity.
agent_pid=$(launchctl print "$DOMAIN/$LABEL" 2>/dev/null | awk '$1 == "pid" { print $3; exit }' || true)
others=$(pgrep -f -- "--state-dir $STATE_DIR" | grep -vx "${agent_pid:-none}" | tr '\n' ' ' || true)
[ -z "$others" ] || fail "a Console started outside launchd is using $STATE_DIR (pid ${others% }); stop it with: kill ${others% }"

mkdir -p "$(dirname "$PLIST")"
if turned_off; then
	# The owner's choice holds: install, but do not load.
	if [ -f "$PLIST" ] && cmp -s "$new_plist" "$PLIST"; then
		ok "launchd agent file up to date ($PLIST)"
	else
		install -m 0644 "$new_plist" "$PLIST"
		changed "launchd agent file installed ($PLIST)"
	fi
	ok "the Console is turned off and stays off; turn it on with: \"$BIN\" on"
elif [ -f "$PLIST" ] && cmp -s "$new_plist" "$PLIST"; then
	ok "launchd agent file up to date ($PLIST)"
	if ! loaded; then
		bootstrap
		changed "launchd agent loaded"
	elif [ "$binary_changed" = 1 ]; then
		# Reload, not kickstart: launchd keeps the code identity of the executable it loaded and
		# refuses a new one at the same path (last exit reason OS_REASON_CODESIGNING).
		unload
		bootstrap
		changed "Console restarted on the new executable"
	else
		ok "launchd agent loaded"
	fi
else
	if loaded; then unload; fi
	install -m 0644 "$new_plist" "$PLIST"
	bootstrap
	changed "launchd agent installed and started ($LABEL)"
fi

turned_off || check_running

step "Menu bar item (turns the Console off and on)"
# The same executable in its second mode, under an agent of its own, so that it is still there when
# the Console is off. Not restarted after "Quit menu bar item" (exit 0), only after a crash.
cat >"$menu_new" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>$MENU_LABEL</string>
	<key>ProgramArguments</key>
	<array>
		<string>$(xml "$BIN")</string>
		<string>menubar</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>$BREW_PREFIX/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>$(xml "$LOG_DIR/menubar.log")</string>
	<key>StandardErrorPath</key>
	<string>$(xml "$LOG_DIR/menubar.log")</string>
</dict>
</plist>
EOF
plutil -lint -s "$menu_new" || fail "generated menu bar agent file is not valid"
# A new executable needs a reload here too, for the same reason as the Console.
stale=$binary_changed
if [ -f "$MENU_PLIST" ] && cmp -s "$menu_new" "$MENU_PLIST"; then
	ok "menu bar agent file up to date ($MENU_PLIST)"
else
	install -m 0644 "$menu_new" "$MENU_PLIST"
	changed "menu bar agent file installed ($MENU_PLIST)"
	stale=1
fi
if turned_off "$MENU_LABEL"; then
	# "Start at login" is unticked: leave it so. One that is running now still gets the new executable.
	if [ "$stale" = 1 ] && loaded "$MENU_LABEL"; then
		unload "$MENU_LABEL"
		launchctl enable "$DOMAIN/$MENU_LABEL"
		bootstrap "$MENU_LABEL" "$MENU_PLIST"
		launchctl disable "$DOMAIN/$MENU_LABEL"
		check_running "$MENU_LABEL"
		changed "menu bar item restarted (still not starting at login)"
	else
		ok "menu bar item does not start at login (unticked in its menu)"
	fi
elif [ "$stale" = 0 ] && running "$MENU_LABEL"; then
	ok "menu bar item running"
else
	if loaded "$MENU_LABEL"; then unload "$MENU_LABEL"; fi
	bootstrap "$MENU_LABEL" "$MENU_PLIST"
	check_running "$MENU_LABEL"
	changed "menu bar item started"
fi

step "Claude Code hooks (Session status on the Sessions board)"
# Every Claude session on the Host reports its status through `console hook`. Only the Console's own
# entries are touched; the first time, the owner is asked. Remove them with: "$BIN" hooks uninstall
SETTINGS="$HOME/.claude/settings.json"
hooks_install() {
	out=$("$BIN" hooks install --settings "$SETTINGS") || fail "could not merge the hooks into $SETTINGS"
	case "$out" in
	*"already up to date"*) ok "hooks in $SETTINGS" ;;
	*) changed "${out#"$SETTINGS: "}" ;;
	esac
}
if [ -f "$SETTINGS" ] && grep -qF "/console' hook" "$SETTINGS"; then
	hooks_install
elif [ -t 0 ]; then
	printf '  Merge the Console'"'"'s hooks into %s? A backup is made first. [y/N] ' "$SETTINGS"
	read -r answer
	case "$answer" in
	[yY]*) hooks_install ;;
	*) warn "hooks not installed: the Sessions board shows no status until they are (run this script again)" ;;
	esac
else
	warn "hooks not installed (no terminal to ask in); run this script from a terminal"
fi

step "Uploads folder (files sent from the Phone to a session)"
# Each Console session starts with --add-dir on its own folder under UPLOADS. Claude asks to trust a
# folder it has not worked in, in every new session, unless a folder above it is trusted: marking
# UPLOADS trusted, once, in Claude's own state file stops the prompt. Undo: remove its entry from
# "projects" in ~/.claude.json.
UPLOADS="$HOME/Library/Caches/Console/uploads"
CLAUDE_STATE="$HOME/.claude.json"
if [ -d "$UPLOADS" ]; then
	ok "uploads folder present ($UPLOADS)"
else
	mkdir -p "$UPLOADS" && chmod 0700 "$UPLOADS"
	changed "uploads folder made ($UPLOADS)"
fi
trust_uploads() {
	out=$("$BIN" trust-uploads --claude-state "$CLAUDE_STATE" --dir "$UPLOADS") || fail "could not mark $UPLOADS trusted in $CLAUDE_STATE"
	# A Claude session running now may write its own copy of the file over this one: read it back.
	sleep 2
	if "$BIN" trust-uploads --check --claude-state "$CLAUDE_STATE" --dir "$UPLOADS" >/dev/null; then
		changed "${out#"$UPLOADS: "}"
	else
		warn "a running Claude wrote $CLAUDE_STATE over the change; run this script again"
	fi
}
if "$BIN" trust-uploads --check --claude-state "$CLAUDE_STATE" --dir "$UPLOADS" >/dev/null 2>&1; then
	ok "uploads folder trusted by Claude"
elif [ -t 0 ]; then
	printf '  Mark %s as trusted in %s, so Claude does not ask in every new session? A backup is made first. [y/N] ' "$UPLOADS" "$CLAUDE_STATE"
	read -r answer
	case "$answer" in
	[yY]*) trust_uploads ;;
	*) warn "uploads folder not trusted: each new session asks to trust its folder (run this script again)" ;;
	esac
else
	warn "uploads folder not trusted (no terminal to ask in); run this script from a terminal"
fi

printf '\n'
if [ "$changes" = 0 ]; then echo "Nothing changed: the Host was already set up."; else echo "$changes change(s) made."; fi
[ "$warnings" = 0 ] || echo "$warnings warning(s) above need a manual step."
echo "Console log: $LOG_DIR/console.log"
