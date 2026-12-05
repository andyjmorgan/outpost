#!/usr/bin/env bash
# Builds and packages the desktop app (docs/desktop.md). Run from desktop/.
#
#   scripts/package.sh <target> <version>
#
# target:  darwin   a universal Outpost.app, zipped, and a .dmg     (on macOS)
#          linux    .deb and .rpm for this machine's architecture,   (on Linux, with GTK 4 and
#                   and an AppImage on amd64                          WebKitGTK 6.0 dev packages)
#          windows  outpost-desktop.exe and a per-user installer,    (anywhere, with makensis;
#                   for amd64 and arm64                               on Windows, from Git Bash)
# version: v0.1.N; the release's version.
#
# The web client is built from ../web and embedded, unless SKIP_WEB=1 and frontend/dist is
# already there. Packages land in dist/. Nothing is signed yet: see docs/desktop.md.
set -euo pipefail

target=${1:?target: darwin, linux or windows}
version=${2:?version, e.g. v0.1.42}
plain=${version#v} # 0.1.42, for the platforms' own version fields
case "$plain" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) plain=0.0.0 ;; # a development build
esac
cd "$(dirname "$0")/.."
root=$PWD
out=$root/dist
rm -rf "$out" bin && mkdir -p "$out" bin
wails=${WAILS:-wails3}
flags=(-tags production -trimpath -buildvcs=false)
ldflags="-w -s -X main.version=$version"

if [ "${SKIP_WEB:-}" != 1 ]; then
  (cd ../web && npm ci --no-audit --no-fund && npm run build)
  rm -rf frontend/dist && mkdir -p frontend/dist
  cp -R ../web/dist/. frontend/dist/
  touch frontend/dist/.gitkeep
fi
test -f frontend/dist/index.html || { echo "no web client in frontend/dist" >&2; exit 1; }

sub() { sed "s/@VERSION@/$plain/g" "$1"; }
# A path as makensis wants it: on Windows itself (Git Bash) it does not take forward slashes.
native() { if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else printf '%s' "$1"; fi; }

case "$target" in
darwin)
  for arch in amd64 arm64; do
    CGO_ENABLED=1 GOOS=darwin GOARCH=$arch MACOSX_DEPLOYMENT_TARGET=12.0 \
      CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 \
      go build "${flags[@]}" -ldflags "$ldflags" -o "bin/outpost-desktop-$arch" .
  done
  lipo -create -output bin/outpost-desktop bin/outpost-desktop-amd64 bin/outpost-desktop-arm64
  app=bin/Outpost.app
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cp bin/outpost-desktop "$app/Contents/MacOS/"
  cp build/darwin/icons.icns "$app/Contents/Resources/"
  sub build/darwin/Info.plist > "$app/Contents/Info.plist"
  # Ad hoc: Gatekeeper still warns, but Apple silicon refuses to run an unsigned binary at all.
  xattr -cr "$app"
  codesign --force --deep --sign - "$app"
  ditto -c -k --keepParent "$app" "$out/Outpost-$version-macos-universal.zip"
  stage=$(mktemp -d)
  cp -R "$app" "$stage/" && ln -s /Applications "$stage/Applications"
  hdiutil create -volname Outpost -srcfolder "$stage" -ov -format UDZO "$out/Outpost-$version-macos-universal.dmg"
  ;;
linux)
  arch=$(go env GOARCH)
  CGO_ENABLED=1 go build "${flags[@]}" -ldflags "$ldflags" -o bin/outpost-desktop .
  sub build/linux/nfpm.yaml | sed "s/@ARCH@/$arch/" > bin/nfpm.yaml
  for fmt in deb rpm; do
    "$wails" tool package -name outpost-desktop -format "$fmt" -config bin/nfpm.yaml -out "$out"
  done
  if [ "$arch" = amd64 ]; then
    work=$(mktemp -d)
    cp bin/outpost-desktop build/linux/outpost-desktop.png build/linux/outpost-desktop.desktop "$work/"
    (cd "$work" && "$wails" generate appimage -binary outpost-desktop -icon outpost-desktop.png \
      -desktopfile outpost-desktop.desktop -outputdir "$out" -builddir "$work/build")
    for f in "$out"/*.AppImage; do mv "$f" "$out/Outpost-$version-linux-x86_64.AppImage"; done
  fi
  # Name every package by version and architecture.
  for f in "$out"/*.deb "$out"/*.rpm; do
    ext=${f##*.}
    mv "$f" "$out/outpost-desktop-$version-linux-$arch.$ext"
  done
  ;;
windows)
  sub build/windows/info.json > bin/info.json
  sub build/windows/outpost-desktop.exe.manifest > bin/manifest.xml
  for arch in amd64 arm64; do
    "$wails" generate syso -arch "$arch" -icon build/windows/icon.ico -manifest bin/manifest.xml \
      -info bin/info.json -out "rsrc_windows_$arch.syso"
    GOOS=windows GOARCH=$arch CGO_ENABLED=0 \
      go build "${flags[@]}" -ldflags "$ldflags -H windowsgui" -o "bin/outpost-desktop-$arch.exe" .
    rm -f "rsrc_windows_$arch.syso"
    cp "bin/outpost-desktop-$arch.exe" "$out/outpost-desktop-$version-windows-$arch.exe"
    (cd build/windows && makensis -V2 -DVERSION="$plain" -DARCH="$arch" \
      -DBINARY="$(native "$root/bin/outpost-desktop-$arch.exe")" \
      -DOUTFILE="$(native "$out/Outpost-$version-windows-$arch-setup.exe")" installer.nsi)
  done
  ;;
*)
  echo "unknown target $target" >&2
  exit 2
  ;;
esac
ls -l "$out"
