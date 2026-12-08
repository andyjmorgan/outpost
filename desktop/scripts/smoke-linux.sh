#!/usr/bin/env bash
# Checks that the Linux app starts: its loopback server answers, its web view's process
# (WebKitWebProcess) comes up and stays up, and WebKit's sandbox didn't fail.
#
#   scripts/smoke-linux.sh [binary]     (default /usr/bin/outpost-desktop, as the .deb installs it)
#
# Without a display it runs under xvfb-run. CI installs the .deb and runs this, because a window
# that fails to start passes every other test: on Ubuntu 24.04 WebKitGTK's sandbox needs the
# package's AppArmor profile (build/linux/apparmor-profile, AGENTS.md "Desktop app"). It only stops the
# processes it started, and refuses to run while another copy of the app holds the port.
set -u
bin=${1:-/usr/bin/outpost-desktop}
port=47615
wait_s=${SMOKE_TIMEOUT:-60} # software rendering under Xvfb can take a while to start WebKit
hold_s=5                    # how long the web process must stay up

if curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$port/"; then
  echo "something already serves 127.0.0.1:$port (a running copy of the app?): close it first" >&2
  exit 2
fi

log=$(mktemp)
if [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
  setsid xvfb-run -a "$bin" >"$log" 2>&1 &
else
  setsid "$bin" >"$log" 2>&1 &
fi
pid=$! # leads its own process group, so the whole tree can be stopped and nothing else

# webproc prints the pid of a WebKitWebProcess in the started process group, if there is one.
webproc() { pgrep -g "$pid" -f WebKitWebProcess | head -1; }

ok=1
reason="no web view process within ${wait_s}s"
deadline=$((SECONDS + wait_s))
while [ $SECONDS -lt $deadline ]; do
  if ! kill -0 "$pid" 2>/dev/null; then reason="the app exited"; break; fi
  if grep -q '^bwrap:' "$log"; then reason="WebKit's sandbox failed"; break; fi
  wp=$(webproc)
  if [ -n "$wp" ] && curl -fsS -o /dev/null --max-time 2 "http://127.0.0.1:$port/" 2>/dev/null; then
    sleep "$hold_s"
    if grep -q '^bwrap:' "$log"; then reason="WebKit's sandbox failed"
    elif ! kill -0 "$pid" 2>/dev/null; then reason="the app exited"
    elif [ -z "$(webproc)" ]; then reason="the web view process exited"
    else ok=0
    fi
    break
  fi
  sleep 1
done

# Stop what was started, and only that: TERM, then KILL after a few seconds.
kill -TERM -- "-$pid" 2>/dev/null
for _ in 1 2 3 4 5; do kill -0 -- "-$pid" 2>/dev/null || break; sleep 1; done
kill -KILL -- "-$pid" 2>/dev/null
wait "$pid" 2>/dev/null

if [ "$ok" = 0 ]; then
  echo "the app started"
else
  echo "the app did not start: $reason" >&2
  cat "$log" >&2
fi
rm -f "$log"
exit "$ok"
