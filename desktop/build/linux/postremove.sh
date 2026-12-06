#!/bin/sh
# Removes the AppArmor profile postinstall.sh installed, when the package itself goes: a deb's
# "remove" or "purge", or an rpm erase (no versions left). Upgrades, failed upgrades and aborts
# keep it. A profile changed locally since it was installed is left in place.
set -e
case "$1" in
remove | purge | 0) ;;
*) exit 0 ;;
esac
dst=/etc/apparmor.d/outpost-desktop
stamp=/var/lib/outpost-desktop/apparmor-profile.sha256
if [ -f "$dst" ] && [ -f "$stamp" ] && [ "$(sha256sum "$dst" | cut -d' ' -f1)" = "$(cat "$stamp")" ]; then
  if command -v apparmor_parser >/dev/null 2>&1 && [ -d /sys/kernel/security/apparmor ]; then
    apparmor_parser -R "$dst" 2>/dev/null || true
  fi
  rm -f "$dst"
fi
rm -f "$stamp"
rmdir /var/lib/outpost-desktop 2>/dev/null || true
exit 0
