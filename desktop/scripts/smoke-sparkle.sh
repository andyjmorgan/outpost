#!/usr/bin/env bash
# Check the packaged universal app, then start its Sparkle bridge in an isolated Cocoa bundle.
# Never launches Outpost or installs an update. Run from desktop/ on macOS, after package.sh.
set -euo pipefail
cd "$(dirname "$0")/.."
app="$PWD/bin/Outpost.app"
framework="$app/Contents/Frameworks/Sparkle.framework"
codesign --verify --deep --strict "$app"
lipo "$app/Contents/MacOS/outpost-desktop" -verify_arch x86_64 arm64
lipo "$framework/Sparkle" -verify_arch x86_64 arm64
otool -L "$app/Contents/MacOS/outpost-desktop" | grep -F '@rpath/Sparkle.framework/'
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
probe="$work/Probe.app"
mkdir -p "$probe/Contents/MacOS" "$probe/Contents/Frameworks"
cp -R "$framework" "$probe/Contents/Frameworks/"
cp "$app/Contents/Info.plist" "$probe/Contents/Info.plist"
/usr/libexec/PlistBuddy -c 'Set :CFBundleExecutable probe' "$probe/Contents/Info.plist"
/usr/libexec/PlistBuddy -c 'Set :CFBundleIdentifier app.agentoutpost.sparkle-probe' "$probe/Contents/Info.plist"
/usr/libexec/PlistBuddy -c 'Set :SUEnableAutomaticChecks false' "$probe/Contents/Info.plist"
xcrun clang -F "$probe/Contents/Frameworks" -framework Cocoa -framework Sparkle \
  -Wl,-rpath,@executable_path/../Frameworks scripts/smoke-sparkle.m sparkle_darwin.m \
  -o "$probe/Contents/MacOS/probe"
codesign --force --sign - "$probe"
"$probe/Contents/MacOS/probe"
