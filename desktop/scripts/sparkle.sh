#!/usr/bin/env bash
# Fetch the pinned Sparkle distribution. The framework and its helpers are copied into the app
# by package.sh; nothing is fetched at runtime. SHA-256 is from the upstream release asset.
set -euo pipefail
cd "$(dirname "$0")/.."
version=2.10.1
sha256=1a856d2a9edb8e628de88121d7be04cf0e2167f8641650b78fca00b14244cf27
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fL --retry 3 "https://github.com/sparkle-project/Sparkle/releases/download/$version/Sparkle-$version.tar.xz" -o "$work/sparkle.tar.xz"
printf '%s  %s\n' "$sha256" "$work/sparkle.tar.xz" | shasum -a 256 -c -
tar -xJf "$work/sparkle.tar.xz" -C "$work"
rm -rf .sparkle
mkdir .sparkle
cp -R "$work/Sparkle.framework" "$work/bin" "$work/LICENSE" .sparkle/
