#!/usr/bin/env bash
# Builds the release packages for one platform into goport/build/release/ (run from goport/):
#   scripts/package.sh macos   -> GeneExplorer-<v>-macos-universal.dmg (Apple Silicon and Intel in one app)
#   scripts/package.sh windows -> GeneExplorer-<v>-windows-x64-setup.exe and GeneExplorer-<v>-windows-x64-portable.exe
#   scripts/package.sh linux   -> GeneExplorer-<v>-linux-x64.tar.gz (binary, .desktop entry, icon)
# The version comes from VERSION (default: the version in wails.json). Builds are UNSIGNED (see README).
# Afterwards the script checks that no test-mode code is in the binary.
set -euo pipefail

platform="${1:?usage: scripts/package.sh macos|windows|linux}"
version="${VERSION:-$(sed -n 's/.*"productVersion": *"\([^"]*\)".*/\1/p' wails.json)}"
out=build/release
ldflags="-X main.version=${version}"
rm -rf "$out"
mkdir -p "$out"

# The app's own version fields (Info.plist, Windows file info) come from wails.json: use this version
# for the build and put the file back afterwards.
cp wails.json "$out/.wails.json.orig"
trap 'mv "$out/.wails.json.orig" wails.json' EXIT
# Those fields must be numbers (the Windows installer refuses "0.2.0-dev"): use the part before any "-".
numeric="${version%%-*}"
sed -i.tmp "s/\"productVersion\": *\"[^\"]*\"/\"productVersion\": \"${numeric}\"/" wails.json && rm -f wails.json.tmp

# fail if a release binary contains fixture-mode code (it exists only in -tags testmode builds)
check_no_testmode() {
  if grep -aqE 'GENEEXPLORER_TEST_MODE|GENEEXPLORER_FIXTURES|no fixture recorded' "$1"; then
    echo "test-mode code found in $1" >&2
    exit 1
  fi
}

case "$platform" in
macos)
  app=build/bin/GeneExplorer.app
  # Wails signs the app itself; that step fails on folders synced by macOS file providers (they add
  # Finder attributes). The app is built by then, and it is cleaned and signed again just below.
  if ! wails build -clean -platform darwin/universal -ldflags "$ldflags"; then
    [ -x "$app/Contents/MacOS/GeneExplorer" ] || exit 1
    echo "(Wails' own signing step failed; signing below instead)"
  fi
  xattr -cr "$app" # file-sync attributes break signing
  codesign --force --deep -s - "$app" # ad-hoc signature (no Apple certificate): macOS needs one to run arm64 code
  check_no_testmode "$app/Contents/MacOS/GeneExplorer"
  stage="$(mktemp -d)"
  cp -R "$app" "$stage/"
  ln -s /Applications "$stage/Applications"
  hdiutil create -quiet -volname "GeneExplorer ${version}" -srcfolder "$stage" -ov -format UDZO \
    "$out/GeneExplorer-${version}-macos-universal.dmg"
  rm -rf "$stage"
  ;;
windows)
  wails build -clean -platform windows/amd64 -nsis -ldflags "$ldflags"
  check_no_testmode build/bin/GeneExplorer.exe
  cp build/bin/GeneExplorer.exe "$out/GeneExplorer-${version}-windows-x64-portable.exe"
  cp build/bin/GeneExplorer-amd64-installer.exe "$out/GeneExplorer-${version}-windows-x64-setup.exe"
  ;;
linux)
  # Ubuntu 24.04 ships WebKitGTK 4.1, which Wails selects with this build tag.
  wails build -clean -platform linux/amd64 -tags webkit2_41 -ldflags "$ldflags"
  check_no_testmode build/bin/GeneExplorer
  dir="$(mktemp -d)/GeneExplorer-${version}"
  mkdir -p "$dir"
  cp build/bin/GeneExplorer "$dir/"
  cp build/appicon.png "$dir/geneexplorer.png"
  cat >"$dir/geneexplorer.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=GeneExplorer
Comment=Gene explorer for any species
Exec=GeneExplorer
Icon=geneexplorer
Categories=Education;Science;Biology;
DESKTOP
  printf 'GeneExplorer %s for Linux (x64). Needs GTK 3 and WebKitGTK 4.1 (Ubuntu 24.04: sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0).\nRun ./GeneExplorer, or copy geneexplorer.desktop to ~/.local/share/applications and the binary to your PATH.\n' "$version" >"$dir/README.txt"
  tar -C "$(dirname "$dir")" -czf "$out/GeneExplorer-${version}-linux-x64.tar.gz" "$(basename "$dir")"
  ;;
*)
  echo "unknown platform: $platform" >&2
  exit 2
  ;;
esac
ls -l "$out" | grep -v wails.json
