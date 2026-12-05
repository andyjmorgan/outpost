#!/bin/sh
# Installs the AppArmor profile (apparmor-profile) where AppArmor 4 is present: only it knows
# the userns rule, and only it restricts user namespaces. See docs/desktop.md.
set -e
src=/usr/share/outpost-desktop/apparmor-profile
dst=/etc/apparmor.d/outpost-desktop
if [ -f /etc/apparmor.d/abi/4.0 ] && [ -f "$src" ]; then
  cp "$src" "$dst"
  if command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
    apparmor_parser -r -W "$dst" || true
  fi
fi
exit 0
