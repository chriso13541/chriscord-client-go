#!/bin/sh
# Writes the official chriscord-server history into the app, so it can tell
# whether a server runs an official, current build without asking anyone
# (servermanage.go: CheckServerBuild). Every build of the app runs it:
# build-linux.sh, build-windows.sh and chriscord-dist's build-client.sh. On
# a Mac, run it before `wails build`.
#
#   sh scripts/server-commits.sh            → servercommits/official.txt
#   sh scripts/server-commits.sh OUT        → somewhere else
#
# It keeps a copy of the official repository's commits (commits only, no
# files: a few hundred KB) in ~/.cache/chriscord-server.git and refreshes
# it from GitHub's main branch each time. Your own clone of the server isn't
# used, so commits you haven't pushed never count as official.
#
# The list is part of the app, so a signed release signs it too.
#
# Can't reach GitHub: the list already there is kept (with a warning), or,
# with none, the app is built without one and says it can't check versions.
# It never fails the build.
#
# Building from an export of the source (no .git: chriscord-dist's
# builders) that already has the list: that list is used as it is.
set -eu

here=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-$here/servercommits/official.txt}
url=${CHRISCORD_SERVER_URL:-https://github.com/chriso13541/chriscord-server}
cache=${XDG_CACHE_HOME:-$HOME/.cache}/chriscord-server.git

echo "== official chriscord-server history ($url)"
if [ ! -e "$here/.git" ] && [ -s "$out" ] && [ $# -eq 0 ]; then
  echo "   using the list that came with the source ($(grep -cv '^#' "$out") commits)"
  exit 0
fi
ok=1
if ! command -v git >/dev/null 2>&1; then
  echo "   warning: git is missing" >&2; ok=0
elif [ -d "$cache" ]; then
  git --git-dir="$cache" fetch --quiet --force "$url" +refs/heads/main:refs/heads/main || ok=0
elif mkdir -p "$(dirname "$cache")" 2>/dev/null; then
  git clone --quiet --bare --filter=tree:0 "$url" "$cache" || ok=0
else
  echo "   warning: can't write $(dirname "$cache")" >&2; ok=0
fi

if [ "$ok" = 0 ] || ! git --git-dir="$cache" rev-parse --verify --quiet refs/heads/main >/dev/null 2>&1; then
  if [ -s "$out" ]; then
    echo "   warning: couldn't refresh it from GitHub; keeping the list from $(sed -n 's/^# main: [0-9a-f]* //p' "$out")" >&2
  else
    echo "   warning: couldn't fetch it, so this build can't check server versions" >&2
  fi
  exit 0
fi

mkdir -p "$(dirname "$out")" 2>/dev/null || { echo "   warning: can't write $out" >&2; exit 0; }
tmp="$out.tmp.$$"
{
  echo "# chriscord-server's official history (main), newest first: commit, commit time (Unix)."
  echo "# Made by scripts/server-commits.sh. Don't edit; it's remade on every build."
  echo "# main: $(git --git-dir="$cache" log -1 --format='%H %cI' refs/heads/main)"
  git --git-dir="$cache" log --topo-order --format='%H %ct' refs/heads/main
} > "$tmp"
mv "$tmp" "$out"
echo "   $(grep -cv '^#' "$out") commits, latest $(git --git-dir="$cache" log -1 --format='%h (%cs)' refs/heads/main)"
