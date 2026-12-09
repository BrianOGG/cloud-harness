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

version="${CLOUD_HARNESS_VERSION:-0.0.1}"
commit="${CLOUD_HARNESS_COMMIT:-$(git -C "$root" rev-parse --short=12 HEAD 2>/dev/null || echo local)}"
build_version="$version+$commit"
plutil -replace CFBundleShortVersionString -string "$version" "$app/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$version" "$app/Contents/Info.plist"

# The native SwiftUI workspace uses Observation and inspector APIs from macOS 14.
minimum="$(plutil -extract LSMinimumSystemVersion raw "$app/Contents/Info.plist")"
native_arch="$(uname -m)"
universal="${CLOUD_HARNESS_UNIVERSAL:-0}"

build_helper() {
  local arch="$1" output="$2"
  local goarch="$arch"
  if [[ "$arch" == "x86_64" ]]; then
    goarch=amd64
  fi
  (
    cd "$root"
    if [[ -n "${CLOUD_HARNESS_BUILD_TAGS:-}" ]]; then
      set -- -tags "$CLOUD_HARNESS_BUILD_TAGS"
    else
      set --
    fi
    GOOS=darwin GOARCH="$goarch" CGO_ENABLED=0 go build "$@" -trimpath \
      -ldflags="-s -w -X main.version=$build_version" \
      -o "$output" ./cmd/cloud-harness
  )
}

build_swift() {
  local arch="$1" output="$2"
  xcrun swiftc -O -target "$arch-apple-macosx$minimum" \
    "$root"/desktop/macos/*.swift "$root"/desktop/macos/Native/*.swift "$root"/desktop/macos/Native/*/*.swift \
    -framework AppKit -framework SwiftUI -framework WebKit -framework Security -o "$output"
}

if [[ "$universal" == "1" ]]; then
  build_helper arm64 "$staging/helper-arm64"
  build_helper x86_64 "$staging/helper-x86_64"
  lipo -create -output "$app/Contents/Helpers/cloud-harness" "$staging/helper-arm64" "$staging/helper-x86_64"
  build_swift arm64 "$staging/CloudHarness-arm64"
  build_swift x86_64 "$staging/CloudHarness-x86_64"
  lipo -create -output "$app/Contents/MacOS/CloudHarness" "$staging/CloudHarness-arm64" "$staging/CloudHarness-x86_64"
  archive="Cloud-Harness-macOS-universal.zip"
else
  build_helper "$native_arch" "$app/Contents/Helpers/cloud-harness"
  build_swift "$native_arch" "$app/Contents/MacOS/CloudHarness"
  archive="Cloud-Harness-$native_arch.zip"
fi

for binary in "$app/Contents/MacOS/CloudHarness" "$app/Contents/Helpers/cloud-harness"; do
  if ! xcrun vtool -show-build "$binary" | awk -v max="$minimum" '
    function version(s, n) { split(s, n, "."); return n[1] * 65536 + n[2] * 256 + n[3] }
    $1 == "minos" { found = 1; if (version($2) > version(max)) high = 1 }
    END { exit (!found || high) }'; then
    echo "$binary does not declare support for macOS $minimum" >&2
    exit 1
  fi
done
identity="${CLOUD_HARNESS_SIGN_IDENTITY:--}"
sign_args=(--force --sign "$identity")
if [[ "$identity" != "-" ]]; then
  sign_args+=(--options runtime --timestamp)
fi
codesign "${sign_args[@]}" "$app/Contents/Helpers/cloud-harness"
codesign "${sign_args[@]}" "$app"
codesign --verify --strict --deep "$app"

make_zip() {
  rm -f "$staging/$archive"
  ditto -c -k --keepParent "$app" "$staging/$archive"
}

dmg="${archive%.zip}.dmg"
make_dmg() {
  rm -f "$staging/$dmg"
  hdiutil create -quiet -volname "Cloud Harness" -srcfolder "$app" -ov -format UDZO "$staging/$dmg"
  if [[ "$identity" != "-" ]]; then
    codesign --force --sign "$identity" --timestamp "$staging/$dmg"
  fi
}

make_zip
notary_profile="${CLOUD_HARNESS_NOTARY_PROFILE:-}"
if [[ "$identity" != "-" && -n "$notary_profile" ]]; then
  echo "Submitting app for Apple notarization with keychain profile '$notary_profile'"
  xcrun notarytool submit "$staging/$archive" --keychain-profile "$notary_profile" --wait
  xcrun stapler staple "$app"
  # Keep the downloadable zip identical to the stapled app, then notarize the DMG wrapper too.
  make_zip
  make_dmg
  xcrun notarytool submit "$staging/$dmg" --keychain-profile "$notary_profile" --wait
  xcrun stapler staple "$staging/$dmg"
elif [[ "$identity" != "-" ]]; then
  make_dmg
  echo "CLOUD_HARNESS_NOTARY_PROFILE is not set; built a signed but unnotarized DMG." >&2
else
  make_dmg
  echo "CLOUD_HARNESS_SIGN_IDENTITY is not set; built an ad-hoc signed development DMG." >&2
fi

ditto "$app" "$out/Cloud Harness.app"
mv -f "$staging/$archive" "$out/$archive"
mv -f "$staging/$dmg" "$out/$dmg"
printf 'Application: %s\nArchive: %s\nDMG: %s\n' "$out/Cloud Harness.app" "$out/$archive" "$out/$dmg"
