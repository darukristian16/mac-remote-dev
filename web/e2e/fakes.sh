#!/bin/sh
# Usage: fakes.sh <fakeprog binary> <folder>
# Fills <folder> with one fake per external program (symlinks to fakeprog); see cmd/fakeprog.
set -eu
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
mkdir -p "$2"
for p in docker tmux claude launchctl tailscale git ps osascript open df top sysctl; do ln -sf "$bin" "$2/$p"; done
