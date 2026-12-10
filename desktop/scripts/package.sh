#!/usr/bin/env bash
# Builds and packages the desktop app (AGENTS.md "Desktop app"). Run from desktop/.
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
# macOS signing is optional. With MACOS_SIGN_IDENTITY (a Developer ID Application identity in
# the keychain) the app and dmg are signed; with ASC_KEY_PATH, ASC_KEY_ID and ASC_ISSUER_ID too
# they are notarized and stapled. Without them the app is signed ad hoc.
#
# The web client is built from ../web and embedded, unless SKIP_WEB=1 and frontend/dist is
# already there. Packages land in dist/. Windows and Linux are not signed yet: see AGENTS.md "Desktop app".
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

# notarize sends a file to Apple's notary service and waits. It needs an App Store Connect API
# key: ASC_KEY_PATH (the .p8), ASC_KEY_ID and ASC_ISSUER_ID. On a refusal it prints Apple's log.
notarize() {
  local res id
  res=$(xcrun notarytool submit "$1" --key "$ASC_KEY_PATH" --key-id "$ASC_KEY_ID" --issuer "$ASC_ISSUER_ID" \
    --wait --timeout 30m --output-format json)
  echo "$res"
  if ! printf '%s' "$res" | grep -q '"status" *: *"Accepted"'; then
    id=$(printf '%s' "$res" | sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p' | head -1)
    [ -n "$id" ] && xcrun notarytool log "$id" --key "$ASC_KEY_PATH" --key-id "$ASC_KEY_ID" --issuer "$ASC_ISSUER_ID"
    return 1
  fi
}
# A path as makensis wants it: on Windows itself (Git Bash) it does not take forward slashes.
native() { if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else printf '%s' "$1"; fi; }

case "$target" in
darwin)
  scripts/sparkle.sh
  flags=(-tags production,sparkle -trimpath -buildvcs=false)
  for arch in amd64 arm64; do
    CGO_ENABLED=1 GOOS=darwin GOARCH=$arch MACOSX_DEPLOYMENT_TARGET=12.0 \
      CGO_CFLAGS=-mmacosx-version-min=12.0 \
      CGO_LDFLAGS="-mmacosx-version-min=12.0 -Wl,-rpath,@executable_path/../Frameworks" \
      go build "${flags[@]}" -ldflags "$ldflags" -o "bin/outpost-desktop-$arch" .
  done
  lipo -create -output bin/outpost-desktop bin/outpost-desktop-amd64 bin/outpost-desktop-arm64
  app=bin/Outpost.app
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  mkdir -p "$app/Contents/Frameworks"
  cp -R .sparkle/Sparkle.framework "$app/Contents/Frameworks/"
  cp .sparkle/LICENSE "$app/Contents/Resources/Sparkle-LICENSE"
  cp bin/outpost-desktop "$app/Contents/MacOS/"
  cp build/darwin/icons.icns "$app/Contents/Resources/"
  sub build/darwin/Info.plist > "$app/Contents/Info.plist"
  xattr -cr "$app"
  # Outpost is not sandboxed and does not use Sparkle's XPC services. Its installer helpers
  # still need signing, inside out, before the enclosing framework and application.
  framework="$app/Contents/Frameworks/Sparkle.framework"
  rm -rf "$framework/Versions/B/XPCServices" "$framework/XPCServices"
  if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
    # Developer ID, with the hardened runtime and a secure timestamp: what notarization needs.
    for code in "$framework/Versions/B/Autoupdate" "$framework/Versions/B/Updater.app" "$framework"; do
      codesign --force --options runtime --timestamp --sign "$MACOS_SIGN_IDENTITY" "$code"
    done
    codesign --force --options runtime --timestamp --sign "$MACOS_SIGN_IDENTITY" "$app"
  else
    # Ad hoc: Gatekeeper still warns, but Apple silicon refuses to run an unsigned binary at all.
    for code in "$framework/Versions/B/Autoupdate" "$framework/Versions/B/Updater.app" "$framework" "$app"; do
      codesign --force --sign - "$code"
    done
  fi
  codesign --verify --deep --strict "$app"
  zip=$out/Outpost-$version-macos-universal.zip
  dmg=$out/Outpost-$version-macos-universal.dmg
  ditto -c -k --keepParent "$app" "$zip"
  if [ -n "${MACOS_SIGN_IDENTITY:-}" ] && [ -n "${ASC_KEY_PATH:-}" ]; then
    # The app first, so its ticket can be stapled to it before it goes into the zip and the dmg:
    # both then open without a network check.
    notarize "$zip"
    xcrun stapler staple "$app"
    rm "$zip" && ditto -c -k --keepParent "$app" "$zip"
  fi
  stage=$(mktemp -d)
  cp -R "$app" "$stage/" && ln -s /Applications "$stage/Applications"
  hdiutil create -volname Outpost -srcfolder "$stage" -ov -format UDZO "$dmg"
  if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
    codesign --force --timestamp --sign "$MACOS_SIGN_IDENTITY" "$dmg"
    if [ -n "${ASC_KEY_PATH:-}" ]; then
      notarize "$dmg"
      xcrun stapler staple "$dmg"
      spctl --assess --type open --context context:primary-signature --verbose "$dmg"
    fi
    spctl --assess --type execute --verbose "$app"
  fi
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
    (cd build/windows && makensis -V2 -DVERSION="$plain" \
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
