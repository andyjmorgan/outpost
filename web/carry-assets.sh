#!/bin/sh
# Builds the web image's file tree: this build's client, plus the hashed assets of the builds
# before it, so a tab opened before a deploy can still fetch its lazy chunks (Mermaid,
# highlighting, the terminal) afterwards. Without them that tab's import 404s and it can only
# offer a reload (web/src/staleBuild.ts). Used by Dockerfile.web.
#
#   carry-assets.sh <dist> <previous root> <out> <version> <keep>
#
# <dist>           this build (vite's web/dist)
# <previous root>  the previous image's file system: its client in /web, and in /web-builds one
#                  list per build of the asset names that build used. An image with /web but
#                  no lists (a server image from before the split) counts as one build.
# <out>            gets web/ (what is served) and web-builds/ (the lists, not served)
# <keep>           how many builds' assets to keep, this one included
#
# Asset names carry their content hash, so a newer build never overwrites an older file with
# different bytes; a name both builds use is the same file.
set -eu
dist=$1 prev=$2 out=$3 version=$4 keep=$5

case "$keep" in '' | *[!0-9]* | 0) echo "keep must be a positive number (got '$keep')" >&2; exit 1 ;; esac
test -f "$dist/index.html" || { echo "no index.html in $dist" >&2; exit 1; }

mkdir -p "$out/web" "$out/web-builds"
cp -a "$dist/." "$out/web/"
mkdir -p "$out/web/assets"
lists=$(mktemp -d)

# The builds before this one, oldest first, by sequence number.
if ls "$prev/web-builds/"*.list >/dev/null 2>&1; then
  cp "$prev/web-builds/"*.list "$lists/"
elif [ -d "$prev/web/assets" ] && [ -n "$(ls "$prev/web/assets")" ]; then
  ls "$prev/web/assets" > "$lists/000000-previous.list"
fi

last=$(ls "$lists" | sort | tail -n 1 | cut -d- -f1)
# Strip the zero padding before doing arithmetic: the shell reads 000008 as an invalid octal number.
last=$(printf '%s' "$last" | sed 's/^0*//')
next=$(printf '%06d' $(( ${last:-0} + 1 )))
safe=$(printf '%s' "$version" | tr -c 'A-Za-z0-9._' '_')
ls "$dist/assets" 2>/dev/null | sort > "$lists/$next-$safe.list"

carried=0
for list in $(ls "$lists" | sort | tail -n "$keep"); do
  cp "$lists/$list" "$out/web-builds/"
  while read -r name; do
    [ -n "$name" ] || continue
    [ -e "$out/web/assets/$name" ] && continue
    if [ -f "$prev/web/assets/$name" ]; then
      cp -p "$prev/web/assets/$name" "$out/web/assets/"
      carried=$((carried + 1))
    fi
  done < "$lists/$list"
done
rm -rf "$lists"

echo "web $version: $(ls "$dist/assets" 2>/dev/null | wc -l) assets of its own, $carried carried from earlier builds; builds kept: $(ls "$out/web-builds" | tr '\n' ' ')"
