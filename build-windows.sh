#!/bin/sh
# Builds chriscord.exe for Windows as ONE self-contained file: PortAudio,
# Opus and the MinGW runtime (libgcc, winpthread) are linked into the exe
# statically, so whoever runs it needs nothing installed — no MSYS2, no DLLs
# next to it. (FFmpeg is already embedded; see ffmpeg/build-ffmpeg.sh.)
#
# Run it in the "MSYS2 MINGW64" shell, from the repo folder:
#   sh build-windows.sh
#
# Needs (build machine only — not the people you send it to):
#   pacman -S --needed mingw-w64-x86_64-gcc mingw-w64-x86_64-pkgconf \
#                      mingw-w64-x86_64-portaudio mingw-w64-x86_64-opus
#   plus Go and the wails CLI, installed in Windows as usual — this script
#   finds them in their standard places (C:\Program Files\Go\bin and
#   %USERPROFILE%\go\bin), even though the MSYS2 shell doesn't see them.
#
# How it works:
#   * The Go bindings ask pkg-config how to link PortAudio and Opus. Normally
#     that names the DLLs; with --static it also lists everything those
#     libraries need from Windows (winmm, ole32, setupapi…). Go can't be told
#     to add --static, so a tiny wrapper that does is put first in the PATH
#     and handed to Go as PKG_CONFIG.
#   * -linkmode=external hands the final link to MinGW's gcc. (Go can link
#     cgo programs on Windows by itself, but its own linker ignores
#     -extldflags and links the DLL versions — that's how the DLLs ended up
#     next to the exe.)
#   * -extldflags=-static makes the linker take the .a (static) versions of
#     every library instead of the .dll.a ones.
#   * -tags nolibopusfile leaves out the Opus *file* reader (opusfile, and the
#     libogg it needs): chriscord only encodes and decodes Opus packets, it
#     never opens .opus files, so it needs neither.
#
# The exe's icon is build/windows/icon.ico (Wails builds it into the exe;
# only if that file is missing does it make one from build/appicon.png).
#
# At the end it lists the DLLs the exe still loads: they should all be
# Windows' own (in C:\Windows). Anything from mingw64 means something wasn't
# linked statically.
set -eu

case "${MSYSTEM:-}" in
  MINGW64) ;;
  *) echo "Run this in the MSYS2 MINGW64 shell (MSYSTEM is '${MSYSTEM:-unset}')." >&2; exit 1 ;;
esac
# The MSYS2 shell starts with a minimal PATH that leaves out programs
# installed in Windows itself — Go and wails among them. Add their usual
# places (the Go installer's, and where `go install` puts wails).
GO_DIRS="/c/Program Files/Go/bin"
if [ -n "${USERPROFILE:-}" ]; then GO_DIRS="$GO_DIRS
$(cygpath -u "$USERPROFILE")/go/bin"; fi
if [ -n "${GOPATH:-}" ]; then GO_DIRS="$GO_DIRS
$(cygpath -u "$GOPATH")/bin"; fi
OLD_IFS=$IFS; IFS='
'
for d in $GO_DIRS; do
  if [ -d "$d" ]; then
    case ":$PATH:" in *":$d:"*) ;; *) PATH="$PATH:$d" ;; esac
  fi
done
IFS=$OLD_IFS
export PATH
for tool in gcc pkg-config go wails cygpath; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing: $tool (see the top of this file)" >&2; exit 1; }
done
for pc in portaudio-2.0 opus; do
  pkg-config --exists "$pc" || { echo "missing library: $pc — pacman -S the packages at the top of this file" >&2; exit 1; }
done

# The pkg-config wrapper: a .bat, because Go (a Windows program) starts it
# directly, and Windows can't run a shell script.
WRAP_DIR=$(mktemp -d)
trap 'rm -rf "$WRAP_DIR"' EXIT
REAL_PKGCONFIG=$(cygpath -w "$(command -v pkg-config)")
printf '@"%s" --static %%*\r\n' "$REAL_PKGCONFIG" > "$WRAP_DIR/pkg-config-static.bat"
export PATH="$WRAP_DIR:$PATH"
export PKG_CONFIG=pkg-config-static
export CGO_ENABLED=1
# MSYS2's PortAudio doesn't list what it needs from Windows for a static
# link (its pkg-config file has no Libs.private), so name it here: the
# multimedia (winmm), COM (ole32, uuid) and device-setup (setupapi)
# libraries its MME/WASAPI/WDM-KS backends use. Extra ones cost nothing.
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -lwinmm -lole32 -luuid -lsetupapi"

# The icon that goes into the exe.
ICON=build/windows/icon.ico
if [ -f "$ICON" ]; then
  echo "== icon: $ICON ($(du -h "$ICON" | cut -f1))"
else
  echo "== icon: $ICON is missing — Wails will make one from build/appicon.png"
fi

echo "== linking against (static):"
echo "   portaudio: $(pkg-config --static --libs portaudio-2.0)"
echo "   opus:      $(pkg-config --static --libs opus)"

# DLLs left in build/bin by an earlier, non-static build: the exe doesn't
# need them, and they'd hide a problem (the exe would only run from here).
rm -f build/bin/*.dll

# The exe being replaced can't be running (Windows locks it).
if [ -f build/bin/chriscord.exe ] && ! rm -f build/bin/chriscord.exe 2>/dev/null; then
  echo "build/bin/chriscord.exe is in use — close chriscord, then run this again." >&2; exit 1
fi
# The official chriscord-server history, built in (server version checks).
sh scripts/server-commits.sh

wails build -platform windows/amd64 -tags nolibopusfile -ldflags "-linkmode=external -extldflags=-static" "$@"

EXE=build/bin/chriscord.exe
echo
echo "== DLLs $EXE still loads (should all be in /c/Windows):"
ldd "$EXE" | sed 's/^/   /'
if ldd "$EXE" | grep -qi '/mingw64/'; then
  echo
  echo "!! Some come from mingw64 — those would be missing on other computers." >&2
  exit 1
fi
echo
# Explorer caches icons by file path, so a rebuilt exe in the same place
# can keep showing the old icon. Ask Windows to refresh its icon cache.
ie4uinit.exe -show >/dev/null 2>&1 || true

echo "Done: $EXE ($(du -h "$EXE" | cut -f1)) — send just this file."
