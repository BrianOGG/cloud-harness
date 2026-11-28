#!/usr/bin/env bash
set -euo pipefail

if [[ "$(uname -s)" != Darwin ]]; then
  echo "Build the macOS application on a Mac with Xcode Command Line Tools and Go." >&2
  exit 1
fi
root="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:-$root/bin/macos}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT
app="$staging/Cloud Harness.app"
mkdir -p "$app/Contents/"{MacOS,Helpers,Resources}
cp "$root/desktop/macos/Info.plist" "$app/Contents/Info.plist"
cp "$root/desktop/macos/CloudHarness.icns" "$app/Contents/Resources/"

# The embedded Vite bundle targets Safari 16.4, included in Ventura 13.3.
export MACOSX_DEPLOYMENT_TARGET=13.3
(
  cd "$root"
  CGO_ENABLED=0 go build -trimpath -o "$app/Contents/Helpers/cloud-harness" ./cmd/cloud-harness
)
xcrun swiftc -O "$root"/desktop/macos/*.swift -framework AppKit -framework WebKit -framework Security -o "$app/Contents/MacOS/CloudHarness"
codesign --force --sign - "$app/Contents/Helpers/cloud-harness"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"

archive="Cloud-Harness-$(uname -m).zip"
ditto -c -k --keepParent "$app" "$staging/$archive"
ditto "$app" "$out/Cloud Harness.app"
mv -f "$staging/$archive" "$out/$archive"
printf 'Application: %s\nArchive: %s\n' "$out/Cloud Harness.app" "$out/$archive"
