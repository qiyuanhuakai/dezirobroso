#!/usr/bin/env bash
# Always start a fresh private display. Never send test input to the user's desktop.
set -euo pipefail
bin=$(realpath "$1")
model=$(realpath "$2")
work=$(mktemp -d)
trap 'rm -f "$work/probe" "$work/host.log"; rmdir "$work"' EXIT
cc -O2 -Wall -Wextra -Werror "$(dirname "$0")/pet-x11-probe.c" -lX11 -lXext -lXtst -o "$work/probe"
export LIBGL_ALWAYS_SOFTWARE=1
xvfb-run -a -s '-screen 0 1280x900x24 +extension GLX +extension Composite -nolisten tcp' bash -se -- "$bin" "$model" "$work" <<'TEST'
set -euo pipefail
export DZ_TEST_DISPLAY="$DISPLAY"
if [[ "${DZ_TEST_WM:-0}" == 1 ]]; then
    openbox >/dev/null 2>&1 &
    sleep .6
fi
if [[ "${DZ_TEST_COMPOSITE:-1}" == 1 ]] && command -v xcompmgr >/dev/null; then
    xcompmgr -n >/dev/null 2>&1 &
    sleep .25
fi
"$1" -events -size 360 "$2" >"$3/host.log" 2>&1 &
pid=$!
trap 'cat "$3/host.log"; if kill -0 "$pid" 2>/dev/null; then kill "$pid"; fi' EXIT
timeout 25s "$3/probe"
wait "$pid"
grep -q '^event=rest asleep=true' "$3/host.log"
grep -q '^event=tap asleep=false' "$3/host.log"
test "$(grep -c '^event=tap' "$3/host.log")" = 1
TEST
