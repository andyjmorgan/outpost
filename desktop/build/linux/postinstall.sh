#!/bin/sh
# Installs the AppArmor profile (apparmor-profile) where AppArmor 4 is present: only it knows the
# userns rule, and it is what restricts user namespaces (Ubuntu 24.04). See AGENTS.md "Desktop app".
#
# The profile in /etc/apparmor.d is replaced only if it is the one this package put there: a
# checksum of what was installed is kept beside the package's copy. An administrator's own
# version is left alone (local additions belong in /etc/apparmor.d/local/outpost-desktop), and
# a profile disabled under /etc/apparmor.d/disable is installed but not loaded.
set -e
src=/usr/share/outpost-desktop/apparmor-profile
dst=/etc/apparmor.d/outpost-desktop
stamp=/var/lib/outpost-desktop/apparmor-profile.sha256
[ -f /etc/apparmor.d/abi/4.0 ] && [ -f "$src" ] || exit 0

sum() { sha256sum "$1" | cut -d' ' -f1; }
if [ -f "$dst" ] && ! { [ -f "$stamp" ] && [ "$(sum "$dst")" = "$(cat "$stamp")" ]; }; then
  echo "outpost-desktop: $dst was changed locally; leaving it as it is" >&2
else
  cp "$src" "$dst"
  mkdir -p "$(dirname "$stamp")"
  sum "$dst" >"$stamp"
fi

if [ -e /etc/apparmor.d/disable/outpost-desktop ]; then
  exit 0
fi
if command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
  apparmor_parser -r -W "$dst" ||
    echo "outpost-desktop: the AppArmor profile did not load; the window may not start (see AGENTS.md, Desktop app)" >&2
fi
exit 0
