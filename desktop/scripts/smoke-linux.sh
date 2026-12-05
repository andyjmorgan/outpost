#!/usr/bin/env bash
# Checks that the Linux app starts: its window opens and its loopback server answers.
#
#   scripts/smoke-linux.sh [binary]     (default /usr/bin/outpost-desktop, as the .deb installs it)
#
# Run under a display, or with xvfb-run on the path. CI installs the .deb and runs this, because
# a window that fails to start passes every other test: on Ubuntu 24.04 WebKitGTK's sandbox
# needs the package's AppArmor profile (build/linux/apparmor-profile, docs/desktop.md).
set -u
bin=${1:-/usr/bin/outpost-desktop}
log=$(mktemp)
if [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
  xvfb-run -a "$bin" >"$log" 2>&1 &
else
  "$bin" >"$log" 2>&1 &
fi
pid=$!
ok=1
for _ in $(seq 1 30); do
  kill -0 "$pid" 2>/dev/null || break
  if curl -fsS -o /dev/null http://127.0.0.1:47615/ 2>/dev/null; then
    # Answering is not enough: the web view starts after the server, and fails after it too.
    sleep 3
    kill -0 "$pid" 2>/dev/null && ok=0
    break
  fi
  sleep 1
done
pkill -x outpost-desktop || true
wait "$pid" 2>/dev/null
if [ "$ok" = 0 ]; then
  echo "the app started"
else
  echo "the app did not start:" >&2
  cat "$log" >&2
fi
rm -f "$log"
exit "$ok"
