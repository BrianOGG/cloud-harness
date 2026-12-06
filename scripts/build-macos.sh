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

# The native SwiftUI workspace uses Observation and inspector APIs from macOS 14.
minimum="$(plutil -extract LSMinimumSystemVersion raw "$app/Contents/Info.plist")"
arch="$(uname -m)"
(
  cd "$root"
  if [[ -n "${CLOUD_HARNESS_BUILD_TAGS:-}" ]]; then
    CGO_ENABLED=0 go build -tags "$CLOUD_HARNESS_BUILD_TAGS" -trimpath -o "$app/Contents/Helpers/cloud-harness" ./cmd/cloud-harness
  else
    CGO_ENABLED=0 go build -trimpath -o "$app/Contents/Helpers/cloud-harness" ./cmd/cloud-harness
  fi
)
xcrun swiftc -O -target "$arch-apple-macosx$minimum" "$root"/desktop/macos/*.swift "$root"/desktop/macos/Native/*.swift "$root"/desktop/macos/Native/Settings/*.swift -framework AppKit -framework SwiftUI -framework WebKit -framework Security -o "$app/Contents/MacOS/CloudHarness"
for binary in "$app/Contents/MacOS/CloudHarness" "$app/Contents/Helpers/cloud-harness"; do
  if ! xcrun vtool -show-build "$binary" | awk -v max="$minimum" '
    function version(s, n) { split(s, n, "."); return n[1] * 65536 + n[2] * 256 + n[3] }
    $1 == "minos" { found = 1; if (version($2) > version(max)) high = 1 }
    END { exit (!found || high) }'; then
    echo "$binary does not declare support for macOS $minimum" >&2
    exit 1
  fi
done
codesign --force --sign - "$app/Contents/Helpers/cloud-harness"
codesign --force --sign - "$app"
codesign --verify --strict --deep "$app"

archive="Cloud-Harness-$arch.zip"
ditto -c -k --keepParent "$app" "$staging/$archive"
ditto "$app" "$out/Cloud Harness.app"
mv -f "$staging/$archive" "$out/$archive"
printf 'Application: %s\nArchive: %s\n' "$out/Cloud Harness.app" "$out/$archive"
