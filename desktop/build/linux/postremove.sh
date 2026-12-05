#!/bin/sh
# Removes the AppArmor profile postinstall.sh installed, unless this is an upgrade.
set -e
case "$1" in
upgrade | 1) exit 0 ;; # deb passes "upgrade", rpm the number of versions left installed
esac
dst=/etc/apparmor.d/outpost-desktop
if [ -f "$dst" ]; then
  if command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
    apparmor_parser -R "$dst" 2>/dev/null || true
  fi
  rm -f "$dst"
fi
exit 0
